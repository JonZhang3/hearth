import { describe, expect, test } from 'bun:test';
import {
  ChatActivitySchema,
  ChatMessageSchema,
  ChatThreadSchema,
  ProviderInstanceIdSchema,
  ThreadIdSchema,
  TurnIdSchema,
  WorkspaceIdSchema,
  type ChatThreadSnapshot,
} from '@hearth/contracts';
import {
  buildChatTimeline,
  formatChatDuration,
  formatWorkingDuration,
  reconcileChatTimeline,
  summarizeChatToolGroup,
  terminalAssistantMessageIds,
  workingTimerDelay,
} from '../src/renderer/features/chat/chat-timeline';

const threadId = ThreadIdSchema.parse('thread-1');
const turnId = TurnIdSchema.parse('turn-1');

/** Creates the smallest valid Thread snapshot needed by Timeline projection tests. */
function snapshot(status: 'idle' | 'running' = 'idle'): ChatThreadSnapshot {
  const createdAt = '2026-09-04T00:00:00.000Z';
  return {
    snapshotSequence: 0,
    thread: ChatThreadSchema.parse({
      id: threadId,
      workspaceId: WorkspaceIdSchema.parse('workspace-1'),
      title: 'Chat',
      providerInstanceId: ProviderInstanceIdSchema.parse('provider-1'),
      modelId: 'model-1',
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 0,
      nextOrdinal: 0,
      configurationLocked: true,
      status,
      activeTurnId: status === 'running' ? turnId : null,
      latestTurn:
        status === 'running'
          ? {
              turnId,
              state: 'running',
              requestedAt: createdAt,
              startedAt: createdAt,
              completedAt: null,
              assistantMessageId: null,
            }
          : null,
      draft: '',
      createdAt,
      updatedAt: createdAt,
    }),
    messages: [],
    activities: [],
  };
}

describe('Chat Timeline', () => {
  test('keeps hidden Agent continuations inside one visible logical Turn', () => {
    const value = snapshot('running');
    const continuationTurnId = TurnIdSchema.parse('turn-continuation');
    value.thread = ChatThreadSchema.parse({
      ...value.thread,
      activeTurnId: continuationTurnId,
      agentTurn: { logicalTurnId: turnId, phase: 'continuation-running' },
    });
    value.messages = [
      ChatMessageSchema.parse({
        id: 'user-root',
        threadId,
        turnId,
        logicalTurnId: turnId,
        ordinal: 0,
        role: 'user',
        source: 'user',
        content: 'Inspect this project',
        status: 'done',
        createdAt: '2026-09-04T00:00:00.000Z',
        updatedAt: '2026-09-04T00:00:00.000Z',
      }),
      ChatMessageSchema.parse({
        id: 'assistant-root',
        threadId,
        turnId,
        logicalTurnId: turnId,
        ordinal: 1,
        role: 'assistant',
        content: 'I started an Agent.',
        status: 'done',
        createdAt: '2026-09-04T00:00:01.000Z',
        updatedAt: '2026-09-04T00:00:01.000Z',
      }),
      ChatMessageSchema.parse({
        id: 'hidden-notification',
        threadId,
        turnId: continuationTurnId,
        logicalTurnId: turnId,
        ordinal: 2,
        role: 'user',
        source: 'agent-notification',
        content: 'Agent finished.',
        status: 'done',
        createdAt: '2026-09-04T00:00:02.000Z',
        updatedAt: '2026-09-04T00:00:02.000Z',
      }),
      ChatMessageSchema.parse({
        id: 'assistant-continuation',
        threadId,
        turnId: continuationTurnId,
        logicalTurnId: turnId,
        ordinal: 3,
        role: 'assistant',
        content: 'Here is the complete result.',
        status: 'streaming',
        createdAt: '2026-09-04T00:00:03.000Z',
        updatedAt: '2026-09-04T00:00:03.000Z',
      }),
    ];
    value.activities = [
      ChatActivitySchema.parse({
        id: 'agent-status',
        threadId,
        turnId,
        logicalTurnId: turnId,
        ordinal: 2,
        kind: 'tool',
        eventType: 'item.updated',
        status: 'running',
        title: 'Agent update',
        payload: {
          toolName: 'agent',
          itemType: 'subagent',
          action: 'tool',
          status: 'inProgress',
        },
        createdAt: '2026-09-04T00:00:02.000Z',
        updatedAt: '2026-09-04T00:00:02.000Z',
      }),
    ];

    const rows = buildChatTimeline(value);
    expect(rows.flatMap((row) => (row.type === 'message' ? [row.value.content] : []))).toEqual([
      'Inspect this project',
      'I started an Agent.',
      'Here is the complete result.',
    ]);
    expect(rows.some((row) => row.type === 'activity' || row.type === 'tool-group')).toBe(false);
    expect(rows.filter((row) => row.type === 'working')).toHaveLength(1);
  });

  test('renders a manual compaction without generic working placeholders', () => {
    const value = snapshot('running');
    value.thread = { ...value.thread, activeTurnId: null, latestTurn: null };
    value.activities = [
      ChatActivitySchema.parse({
        id: 'manual-compaction',
        threadId,
        ordinal: 0,
        kind: 'compaction',
        eventType: 'context.compaction.started',
        status: 'running',
        title: 'Compacting context',
        payload: { trigger: 'manual' },
        createdAt: '2026-09-04T00:00:00.000Z',
        updatedAt: '2026-09-04T00:00:00.000Z',
      }),
    ];

    expect(buildChatTimeline(value).map(({ type }) => type)).toEqual(['activity']);
  });

  test('hides legacy Claude hook lifecycle activities', () => {
    const value = snapshot();
    value.activities = [
      ChatActivitySchema.parse({
        id: 'claude-hook',
        threadId,
        ordinal: 0,
        kind: 'status',
        eventType: 'claude.hook.updated',
        status: 'done',
        title: 'claude hook updated',
        payload: {
          message: {
            type: 'system',
            subtype: 'hook_response',
            hook_event: 'SessionStart',
            outcome: 'success',
          },
        },
        createdAt: '2026-09-04T00:00:00.000Z',
        updatedAt: '2026-09-04T00:00:00.000Z',
      }),
    ];

    expect(buildChatTimeline(value)).toEqual([]);
  });

  test('keeps automatic compaction inside its active Turn', () => {
    const value = snapshot('running');
    value.activities = [
      ChatActivitySchema.parse({
        id: 'automatic-compaction',
        threadId,
        turnId,
        ordinal: 1,
        kind: 'compaction',
        eventType: 'context.compaction.started',
        status: 'running',
        title: 'Compacting context',
        payload: { trigger: 'auto' },
        createdAt: '2026-09-04T00:00:01.000Z',
        updatedAt: '2026-09-04T00:00:01.000Z',
      }),
    ];

    expect(buildChatTimeline(value).map(({ type }) => type)).toEqual([
      'working',
      'thinking',
      'activity',
    ]);
    expect(
      buildChatTimeline(value).find(
        (row) => row.type === 'activity' && row.value.kind === 'compaction',
      ),
    ).toMatchObject({ value: { turnId } });
  });

  test('keeps one stable group identity while adjacent tools append and complete', () => {
    const value = snapshot('running');
    const createdAt = '2026-09-04T00:00:00.000Z';
    value.activities = [
      ChatActivitySchema.parse({
        id: 'tool-1',
        threadId,
        turnId,
        ordinal: 1,
        kind: 'tool',
        eventType: 'item.started',
        status: 'running',
        title: 'Run',
        payload: {},
        createdAt,
        updatedAt: createdAt,
      }),
    ];
    const first = buildChatTimeline(value);
    expect(first.find((row) => row.type === 'tool-group')).toMatchObject({
      id: 'tool-group:tool-1',
      values: [{ id: 'tool-1' }],
    });
    value.activities = [
      { ...value.activities[0]!, status: 'done' },
      ChatActivitySchema.parse({
        id: 'tool-2',
        threadId,
        turnId,
        ordinal: 2,
        kind: 'tool',
        eventType: 'item.started',
        status: 'running',
        title: 'Run',
        payload: {},
        createdAt,
        updatedAt: createdAt,
      }),
    ];
    const appended = buildChatTimeline(value);
    expect(appended.find((row) => row.type === 'tool-group')).toMatchObject({
      id: 'tool-group:tool-1',
      values: [{ id: 'tool-1' }, { id: 'tool-2' }],
    });
    value.messages = [
      ChatMessageSchema.parse({
        id: 'answer',
        threadId,
        turnId,
        role: 'assistant',
        content: 'Done',
        ordinal: 3,
        status: 'done',
        createdAt,
        updatedAt: createdAt,
      }),
    ];
    value.thread = { ...value.thread, status: 'idle', activeTurnId: null };
    const retained = buildChatTimeline(value, { retainProcessTurnIds: new Set([turnId]) });
    expect(retained.map(({ type }) => type)).toEqual(['turn-fold', 'tool-group', 'message']);
    expect(retained.find((row) => row.type === 'tool-group')).toMatchObject({
      id: 'tool-group:tool-1',
      values: [{ id: 'tool-1' }, { id: 'tool-2' }],
    });
    expect(buildChatTimeline(value).filter((row) => row.type === 'tool-group')).toHaveLength(0);
    expect(first[0]?.id).toBe(`turn-fold:${turnId}`);
  });

  test('keeps active and failed calls in a stable Tool group preview', () => {
    const value = snapshot('running');
    const createdAt = '2026-09-04T00:00:00.000Z';
    const tool = (
      id: string,
      ordinal: number,
      status: 'pending' | 'running' | 'done' | 'failed' | 'resolved' = 'running',
    ) =>
      ChatActivitySchema.parse({
        id,
        threadId,
        turnId,
        ordinal,
        kind: 'tool',
        eventType: 'item.updated',
        status,
        title: 'Read',
        payload: { action: 'read' },
        createdAt,
        updatedAt: createdAt,
      });
    value.activities = [tool('first', 1), tool('second', 2)];
    const initial = buildChatTimeline(value);
    const groupId = 'tool-group:first';
    const initialGroup = initial.find((row) => row.id === groupId);
    expect(
      initialGroup?.type === 'tool-group' ? initialGroup.previewValues.map(({ id }) => id) : [],
    ).toEqual(['first', 'second']);

    value.activities = [
      tool('first', 1, 'done'),
      tool('second', 2),
      tool('third', 3, 'pending'),
      tool('failed', 4, 'failed'),
      tool('resolved', 5, 'resolved'),
    ];
    const appended = buildChatTimeline(value);
    const appendedGroup = appended.find((row) => row.id === groupId);
    expect(
      appendedGroup?.type === 'tool-group' ? appendedGroup.values.map(({ id }) => id) : [],
    ).toEqual(['first', 'second', 'third', 'failed', 'resolved']);
    expect(
      appendedGroup?.type === 'tool-group' ? appendedGroup.previewValues.map(({ id }) => id) : [],
    ).toEqual(['second', 'third', 'failed']);
    expect(appendedGroup?.type === 'tool-group' ? appendedGroup.summary : null).toEqual({
      actions: [{ action: 'tool', count: 5 }],
      failed: true,
    });

    value.thread = { ...value.thread, status: 'idle', activeTurnId: null };
    const history = buildChatTimeline(value, { retainProcessTurnIds: new Set([turnId]) });
    const historyGroup = history.find((row) => row.id === groupId);
    expect(historyGroup?.type === 'tool-group' ? historyGroup.previewValues : []).toEqual([]);

    value.messages = [
      ChatMessageSchema.parse({
        id: 'answer',
        threadId,
        turnId,
        role: 'assistant',
        content: 'Done',
        ordinal: 4,
        status: 'done',
        createdAt,
        updatedAt: createdAt,
      }),
    ];
    const folded = buildChatTimeline(value);
    const fold = folded.find((row) => row.type === 'turn-fold');
    const hiddenGroup =
      fold?.type === 'turn-fold' ? fold.hidden.find((row) => row.id === groupId) : undefined;
    expect(hiddenGroup?.type === 'tool-group' ? hiddenGroup.values : []).toHaveLength(5);
    expect(hiddenGroup?.type === 'tool-group' ? hiddenGroup.previewValues : []).toEqual([]);
  });

  test('retains the latest completed Tool until later Turn output replaces it', () => {
    const value = snapshot('running');
    const createdAt = '2026-09-04T00:00:00.000Z';
    const tool = (id: string, ordinal: number, status: 'running' | 'done') =>
      ChatActivitySchema.parse({
        id,
        threadId,
        turnId,
        ordinal,
        kind: 'tool',
        eventType: status === 'running' ? 'item.started' : 'item.completed',
        status,
        title: 'Read',
        payload: { action: 'read' },
        createdAt,
        updatedAt: createdAt,
      });
    const previewIds = () => {
      const group = buildChatTimeline(value).find((row) => row.type === 'tool-group');
      return group?.type === 'tool-group' ? group.previewValues.map(({ id }) => id) : [];
    };

    value.activities = [tool('first', 1, 'running')];
    expect(previewIds()).toEqual(['first']);

    value.activities = [tool('first', 1, 'done')];
    expect(previewIds()).toEqual(['first']);

    value.activities = [tool('first', 1, 'done'), tool('second', 2, 'running')];
    expect(previewIds()).toEqual(['second']);

    value.activities = [tool('first', 1, 'done'), tool('second', 2, 'done')];
    expect(previewIds()).toEqual(['second']);

    value.messages = [
      ChatMessageSchema.parse({
        id: 'answer',
        threadId,
        turnId,
        ordinal: 3,
        role: 'assistant',
        content: 'Answering now',
        status: 'streaming',
        createdAt,
        updatedAt: createdAt,
      }),
    ];
    expect(previewIds()).toEqual([]);

    value.thread = { ...value.thread, status: 'idle', activeTurnId: null };
    expect(previewIds()).toEqual([]);
  });

  test('reuses unchanged row identities while replacing only a streamed Message', () => {
    const value = snapshot('running');
    const user = ChatMessageSchema.parse({
      id: 'user-1',
      threadId,
      turnId,
      role: 'user',
      content: 'Hello',
      ordinal: 0,
      status: 'done',
      createdAt: '2026-09-04T00:00:00.000Z',
      updatedAt: '2026-09-04T00:00:00.000Z',
    });
    const assistant = ChatMessageSchema.parse({
      id: 'assistant-1',
      threadId,
      turnId,
      role: 'assistant',
      content: 'First',
      ordinal: 1,
      status: 'streaming',
      createdAt: '2026-09-04T00:00:01.000Z',
      updatedAt: '2026-09-04T00:00:01.000Z',
    });
    value.messages.push(user, assistant);
    const previous = buildChatTimeline(value);
    value.messages = [
      user,
      { ...assistant, content: 'First second', updatedAt: '2026-09-04T00:00:02.000Z' },
    ];
    const next = reconcileChatTimeline(previous, buildChatTimeline(value));
    expect(next.find(({ id }) => id === 'message:user-1')).toBe(
      previous.find(({ id }) => id === 'message:user-1'),
    );
    expect(next.find(({ id }) => id === 'message:assistant-1')).not.toBe(
      previous.find(({ id }) => id === 'message:assistant-1'),
    );
    expect(next.find(({ id }) => id === `turn-fold:${turnId}`)).toBe(
      previous.find(({ id }) => id === `turn-fold:${turnId}`),
    );
  });

  test('groups adjacent tool calls from the same Turn and keeps chronological order', () => {
    const snapshot = {
      messages: [
        {
          id: 'm1',
          role: 'assistant',
          content: 'done',
          status: 'done',
          createdAt: '2026-01-01T00:00:03.000Z',
          updatedAt: '2026-01-01T00:00:03.000Z',
        },
      ],
      activities: [
        { id: 'a1', kind: 'tool', turnId: 'turn-1', createdAt: '2026-01-01T00:00:01.000Z' },
        { id: 'a2', kind: 'tool', turnId: 'turn-1', createdAt: '2026-01-01T00:00:02.000Z' },
      ],
    } as any;

    const rows = buildChatTimeline(snapshot);

    expect(rows.map(({ type }) => type)).toEqual(['tool-group', 'message']);
    expect(rows[0]?.type === 'tool-group' ? rows[0].values.map(({ id }) => id) : []).toEqual([
      'a1',
      'a2',
    ]);
  });

  test('ignores neutral lifecycle rows while preserving visible group boundaries', () => {
    const value = snapshot('running');
    const secondTurnId = TurnIdSchema.parse('turn-2');
    const createdAt = '2026-09-04T00:00:00.000Z';
    const tool = (id: string, ordinal: number, activityTurnId: typeof turnId) =>
      ChatActivitySchema.parse({
        id,
        threadId,
        turnId: activityTurnId,
        ordinal,
        kind: 'tool',
        eventType: 'item.completed',
        status: 'done',
        title: 'Read',
        payload: { action: 'read' },
        createdAt,
        updatedAt: createdAt,
      });
    value.messages.push(
      ChatMessageSchema.parse({
        id: 'commentary',
        threadId,
        turnId,
        role: 'assistant',
        phase: 'commentary',
        content: 'Checking',
        ordinal: 2,
        status: 'done',
        createdAt,
        updatedAt: createdAt,
      }),
    );
    value.activities.push(
      tool('before-message', 1, turnId),
      tool('after-message', 3, turnId),
      ChatActivitySchema.parse({
        id: 'approval',
        threadId,
        turnId,
        ordinal: 4,
        kind: 'approval',
        eventType: 'approval.resolved',
        status: 'resolved',
        title: 'Approval',
        payload: {},
        createdAt,
        updatedAt: createdAt,
      }),
      tool('after-approval', 5, turnId),
      ChatActivitySchema.parse({
        id: 'diff-update',
        threadId,
        turnId,
        ordinal: 6,
        kind: 'diff',
        eventType: 'codex.diff.updated',
        status: 'done',
        title: 'Files changed',
        payload: {},
        createdAt,
        updatedAt: createdAt,
      }),
      tool('after-diff', 7, turnId),
      ChatActivitySchema.parse({
        id: 'question',
        threadId,
        turnId,
        ordinal: 8,
        kind: 'user-input',
        eventType: 'userInput.resolved',
        status: 'resolved',
        title: 'Question',
        payload: {},
        createdAt,
        updatedAt: createdAt,
      }),
      tool('after-question', 9, turnId),
      ChatActivitySchema.parse({
        id: 'warning',
        threadId,
        turnId,
        ordinal: 10,
        kind: 'warning',
        eventType: 'runtime.warning',
        status: 'done',
        title: 'Warning',
        payload: {},
        createdAt,
        updatedAt: createdAt,
      }),
      tool('after-warning', 11, turnId),
      ChatActivitySchema.parse({
        id: 'error',
        threadId,
        turnId,
        ordinal: 12,
        kind: 'error',
        eventType: 'tool.error',
        status: 'failed',
        title: 'Error',
        payload: {},
        createdAt,
        updatedAt: createdAt,
      }),
      tool('after-error', 13, turnId),
      tool('other-turn', 14, secondTurnId),
    );

    const rows = buildChatTimeline(value);
    const groups = rows.filter((row) => row.type === 'tool-group');
    expect(groups.map((row) => row.values.map(({ id }) => id))).toEqual([
      ['before-message'],
      ['after-message', 'after-approval', 'after-diff'],
      ['after-question'],
      ['after-warning'],
      ['after-error'],
      ['other-turn'],
    ]);
    expect(rows.some((row) => row.type === 'activity' && row.value.kind === 'approval')).toBe(
      false,
    );
    expect(
      rows.some((row) => row.type === 'activity' && row.value.eventType === 'codex.diff.updated'),
    ).toBe(false);
    expect(rows.some((row) => row.type === 'activity' && row.value.kind === 'warning')).toBe(true);
    expect(rows.some((row) => row.type === 'activity' && row.value.kind === 'error')).toBe(true);
  });

  test('marks only actionable calls in earlier active-Turn groups as previewable', () => {
    const value = snapshot('running');
    const createdAt = '2026-09-04T00:00:00.000Z';
    value.activities.push(
      ChatActivitySchema.parse({
        id: 'first',
        threadId,
        turnId,
        ordinal: 1,
        kind: 'tool',
        eventType: 'item.completed',
        status: 'done',
        title: 'Read',
        payload: { action: 'read' },
        createdAt,
        updatedAt: createdAt,
      }),
      ChatActivitySchema.parse({
        id: 'warning',
        threadId,
        turnId,
        ordinal: 2,
        kind: 'warning',
        eventType: 'runtime.warning',
        status: 'done',
        title: 'Warning',
        payload: {},
        createdAt,
        updatedAt: createdAt,
      }),
      ChatActivitySchema.parse({
        id: 'latest',
        threadId,
        turnId,
        ordinal: 3,
        kind: 'tool',
        eventType: 'item.started',
        status: 'running',
        title: 'Run',
        payload: { action: 'run' },
        createdAt,
        updatedAt: createdAt,
      }),
    );

    const rows = buildChatTimeline(value);
    expect(rows.filter((row) => row.type === 'tool-group').map(({ id }) => id)).toEqual([
      'tool-group:first',
      'tool-group:latest',
    ]);
    const groups = rows.filter((row) => row.type === 'tool-group');
    expect(groups[0]?.previewValues).toEqual([]);
    expect(groups[1]?.previewValues.map(({ id }) => id)).toEqual(['latest']);
  });

  test('summarizes file changes by distinct path and exposes historical file-change events as tools', () => {
    const value = snapshot('running');
    value.activities.push(
      ChatActivitySchema.parse({
        id: 'legacy',
        threadId,
        turnId,
        ordinal: 1,
        kind: 'diff',
        eventType: 'codex.fileChange.updated',
        status: 'done',
        title: 'fileChange',
        payload: {
          method: 'item/fileChange/patchUpdated',
          params: { changes: [{ path: 'src/app.ts', diff: 'patch' }] },
        },
        createdAt: '2026-09-04T00:00:01.000Z',
        updatedAt: '2026-09-04T00:00:01.000Z',
      }),
      ChatActivitySchema.parse({
        id: 'current',
        threadId,
        turnId,
        ordinal: 2,
        kind: 'tool',
        eventType: 'item.completed',
        status: 'done',
        title: 'Changed files',
        payload: {
          toolName: 'fileChange',
          toolCallId: 'current',
          itemType: 'file-change',
          action: 'edit',
          changedFiles: ['src/app.ts', 'src/view.ts'],
          status: 'completed',
        },
        createdAt: '2026-09-04T00:00:02.000Z',
        updatedAt: '2026-09-04T00:00:02.000Z',
      }),
    );

    const rows = buildChatTimeline(value);
    const group = rows.find((row) => row.type === 'tool-group');
    expect(group?.type === 'tool-group' ? group.summary : null).toEqual({
      actions: [{ action: 'edit', count: 2 }],
      failed: false,
    });
    expect(summarizeChatToolGroup(value.activities)).toEqual({
      actions: [{ action: 'edit', count: 2 }],
      failed: false,
    });
  });

  test('presents imported file-change history as tool activity without native patch details', () => {
    const value = snapshot();
    value.activities.push(
      ChatActivitySchema.parse({
        id: 'history-change',
        threadId,
        turnId,
        toolCallId: 'change-1',
        ordinal: 1,
        kind: 'diff',
        eventType: 'history.diff',
        status: 'done',
        title: 'fileChange',
        payload: { type: 'fileChange' },
        createdAt: '2026-09-04T00:00:01.000Z',
        updatedAt: '2026-09-04T00:00:01.000Z',
      }),
    );

    const row = buildChatTimeline(value)[0];
    expect(row?.type).toBe('tool-group');
    expect(row?.type === 'tool-group' ? row.summary : null).toEqual({
      actions: [{ action: 'edit', count: 1 }],
      failed: false,
    });
  });

  test('keeps the active Task Plan in the Composer instead of duplicating it in the Timeline', () => {
    const value = snapshot('running');
    value.messages.push(
      ChatMessageSchema.parse({
        id: 'user-1',
        threadId,
        turnId,
        role: 'user',
        content: 'Work',
        ordinal: 0,
        status: 'done',
        createdAt: '2026-09-04T00:00:00.000Z',
        updatedAt: '2026-09-04T00:00:00.000Z',
      }),
    );
    value.activities.push(
      ChatActivitySchema.parse({
        id: 'plan-1',
        threadId,
        turnId,
        ordinal: 1,
        kind: 'plan',
        eventType: 'codex.plan.updated',
        status: 'running',
        title: 'Plan updated',
        payload: {},
        steps: [{ id: '1', title: 'Inspect', status: 'in-progress' }],
        createdAt: '2026-09-04T00:00:01.000Z',
        updatedAt: '2026-09-04T00:00:01.000Z',
      }),
    );

    expect(
      buildChatTimeline(value, { activePlanActivityId: 'plan-1' }).map(({ type }) => type),
    ).toEqual(['message', 'working']);
  });

  test('keeps historical Plan activities out of tool groups', () => {
    const value = snapshot();
    value.activities.push(
      ChatActivitySchema.parse({
        id: 'plan-1',
        threadId,
        turnId,
        ordinal: 1,
        kind: 'plan',
        eventType: 'history.plan',
        status: 'done',
        title: 'Plan',
        detail: '# Proposed work',
        payload: {
          toolName: 'plan',
          toolCallId: 'plan-1',
          itemType: 'plan',
          action: 'tool',
          status: 'completed',
        },
        createdAt: '2026-09-04T00:00:01.000Z',
        updatedAt: '2026-09-04T00:00:01.000Z',
      }),
    );

    expect(buildChatTimeline(value).map(({ type }) => type)).toEqual(['activity']);
  });

  test('collapses imported lifecycle rows that share one tool call identity', () => {
    const value = snapshot('running');
    value.activities.push(
      ChatActivitySchema.parse({
        id: 'start',
        threadId,
        turnId,
        toolCallId: 'call-1',
        ordinal: 1,
        kind: 'tool',
        eventType: 'item.started',
        status: 'running',
        title: 'Change files',
        payload: {
          toolName: 'edit',
          toolCallId: 'call-1',
          itemType: 'file-change',
          action: 'edit',
          changedFiles: ['src/app.ts'],
          status: 'inProgress',
        },
        createdAt: '2026-09-04T00:00:01.000Z',
        updatedAt: '2026-09-04T00:00:01.000Z',
      }),
      ChatActivitySchema.parse({
        id: 'complete',
        threadId,
        turnId,
        toolCallId: 'call-1',
        ordinal: 2,
        kind: 'tool',
        eventType: 'item.completed',
        status: 'done',
        title: 'Changed files',
        detail: 'done',
        payload: {
          toolName: 'edit',
          toolCallId: 'call-1',
          itemType: 'file-change',
          action: 'edit',
          changedFiles: ['src/view.ts'],
          status: 'completed',
        },
        createdAt: '2026-09-04T00:00:02.000Z',
        updatedAt: '2026-09-04T00:00:02.000Z',
      }),
    );

    const group = buildChatTimeline(value).find((row) => row.type === 'tool-group');
    expect(group?.type === 'tool-group' ? group.values : []).toHaveLength(1);
    expect(group?.type === 'tool-group' ? group.summary : null).toEqual({
      actions: [{ action: 'edit', count: 2 }],
      failed: false,
    });
  });

  test('retains each action category in a mixed failed tool summary', () => {
    const activities = [
      ChatActivitySchema.parse({
        id: 'read',
        threadId,
        turnId,
        ordinal: 1,
        kind: 'tool',
        eventType: 'item.completed',
        status: 'done',
        title: 'Read file',
        payload: { toolName: 'read', itemType: 'file-read', action: 'read', status: 'completed' },
        createdAt: '2026-09-04T00:00:01.000Z',
        updatedAt: '2026-09-04T00:00:01.000Z',
      }),
      ChatActivitySchema.parse({
        id: 'run',
        threadId,
        turnId,
        ordinal: 2,
        kind: 'tool',
        eventType: 'item.completed',
        status: 'failed',
        title: 'Ran command',
        payload: { toolName: 'run', itemType: 'command', action: 'run', status: 'failed' },
        createdAt: '2026-09-04T00:00:02.000Z',
        updatedAt: '2026-09-04T00:00:02.000Z',
      }),
    ];

    expect(summarizeChatToolGroup(activities)).toEqual({
      actions: [
        { action: 'read', count: 1 },
        { action: 'run', count: 1 },
      ],
      failed: true,
    });
  });

  test('summarizes one command activity by its structured action rows', () => {
    const activity = ChatActivitySchema.parse({
      id: 'command',
      threadId,
      turnId,
      ordinal: 1,
      kind: 'tool',
      eventType: 'history.tool',
      status: 'done',
      title: 'Command',
      payload: {
        toolName: 'commandExecution',
        itemType: 'command',
        action: 'run',
        status: 'completed',
        data: {
          item: {
            commandActions: [
              { type: 'read', command: 'sed src/app.ts', path: 'src/app.ts' },
              { type: 'search', command: 'rg needle src', path: 'src', query: 'needle' },
              { type: 'unknown', command: 'bun test' },
            ],
          },
        },
      },
      createdAt: '2026-09-04T00:00:01.000Z',
      updatedAt: '2026-09-04T00:00:01.000Z',
    });

    expect(summarizeChatToolGroup([activity])).toEqual({
      actions: [
        { action: 'read', count: 1 },
        { action: 'search', count: 1 },
        { action: 'run', count: 1 },
      ],
      failed: false,
    });
  });

  test('uses provider-neutral ordinals when timestamps arrive out of order', () => {
    const snapshot = {
      messages: [
        {
          id: 'm1',
          role: 'assistant',
          ordinal: 2,
          content: 'done',
          status: 'done',
          createdAt: '2026-01-01T00:00:01.000Z',
          updatedAt: '2026-01-01T00:00:01.000Z',
        },
      ],
      activities: [
        {
          id: 'a1',
          kind: 'tool',
          ordinal: 1,
          turnId: 'turn-1',
          createdAt: '2026-01-01T00:00:03.000Z',
        },
      ],
    } as any;

    expect(buildChatTimeline(snapshot).map(({ type }) => type)).toEqual(['tool-group', 'message']);
  });

  test('shows working and thinking immediately after an optimistic user message', () => {
    const value = snapshot();
    const optimisticMessage = ChatMessageSchema.parse({
      id: 'user-1',
      threadId,
      role: 'user',
      content: 'Hello',
      ordinal: 0,
      status: 'pending',
      createdAt: '2026-09-04T00:00:01.000Z',
      updatedAt: '2026-09-04T00:00:01.000Z',
    });
    expect(buildChatTimeline(value, { optimisticMessage }).map(({ type }) => type)).toEqual([
      'message',
      'working',
      'thinking',
    ]);
  });

  test('does not render a tool group when a Turn has no tool activity', () => {
    const value = snapshot('running');
    value.messages.push(
      ChatMessageSchema.parse({
        id: 'user-1',
        threadId,
        turnId,
        role: 'user',
        content: 'Hello',
        ordinal: 0,
        status: 'done',
        createdAt: '2026-09-04T00:00:00.000Z',
        updatedAt: '2026-09-04T00:00:00.000Z',
      }),
    );
    expect(buildChatTimeline(value).some(({ type }) => type === 'tool-group')).toBe(false);
  });

  test.each([
    ['approval', 'pending'],
    ['approval', 'running'],
    ['user-input', 'pending'],
    ['user-input', 'running'],
  ] as const)('does not show thinking for a %s interaction in %s state', (kind, status) => {
    const value = snapshot('running');
    value.messages.push(
      ChatMessageSchema.parse({
        id: 'user-1',
        threadId,
        turnId,
        role: 'user',
        content: 'Continue',
        ordinal: 0,
        status: 'done',
        createdAt: '2026-09-04T00:00:00.000Z',
        updatedAt: '2026-09-04T00:00:00.000Z',
      }),
    );
    value.activities.push(
      ChatActivitySchema.parse({
        id: `${kind}-1`,
        threadId,
        turnId,
        ordinal: 1,
        kind,
        eventType: `${kind}.requested`,
        status,
        title: 'Input required',
        payload: {},
        createdAt: '2026-09-04T00:00:01.000Z',
        updatedAt: '2026-09-04T00:00:01.000Z',
      }),
    );

    expect(buildChatTimeline(value).map(({ type }) => type)).toEqual(
      kind === 'approval' ? ['message', 'working'] : ['message', 'working', 'activity'],
    );
  });

  test('resolved user interaction does not suppress thinking while the Turn continues', () => {
    const value = snapshot('running');
    value.messages.push(
      ChatMessageSchema.parse({
        id: 'user-1',
        threadId,
        turnId,
        role: 'user',
        content: 'Continue',
        ordinal: 0,
        status: 'done',
        createdAt: '2026-09-04T00:00:00.000Z',
        updatedAt: '2026-09-04T00:00:00.000Z',
      }),
    );
    value.activities.push(
      ChatActivitySchema.parse({
        id: 'approval-1',
        threadId,
        turnId,
        ordinal: 1,
        kind: 'approval',
        eventType: 'approval.resolved',
        status: 'resolved',
        title: 'Approved',
        payload: {},
        createdAt: '2026-09-04T00:00:01.000Z',
        updatedAt: '2026-09-04T00:00:01.000Z',
      }),
    );

    expect(buildChatTimeline(value).map(({ type }) => type)).toEqual([
      'message',
      'working',
      'thinking',
    ]);
  });

  test('keeps the completed Turn header above collapsed and expanded response content', () => {
    const value = snapshot();
    value.messages.push(
      ChatMessageSchema.parse({
        id: 'user-1',
        threadId,
        turnId,
        role: 'user',
        content: 'Work',
        ordinal: 0,
        status: 'done',
        createdAt: '2026-09-04T00:00:00.000Z',
        updatedAt: '2026-09-04T00:00:00.000Z',
      }),
      ChatMessageSchema.parse({
        id: 'reasoning-1',
        threadId,
        turnId,
        role: 'assistant',
        stream: 'reasoning',
        content: 'Thinking',
        ordinal: 1,
        status: 'done',
        createdAt: '2026-09-04T00:00:01.000Z',
        updatedAt: '2026-09-04T00:00:01.000Z',
      }),
      ChatMessageSchema.parse({
        id: 'assistant-1',
        threadId,
        turnId,
        role: 'assistant',
        content: 'Done',
        ordinal: 3,
        status: 'done',
        createdAt: '2026-09-04T00:00:03.000Z',
        updatedAt: '2026-09-04T00:00:03.000Z',
      }),
    );
    value.activities.push(
      ChatActivitySchema.parse({
        id: 'tool-1',
        threadId,
        turnId,
        ordinal: 2,
        kind: 'tool',
        eventType: 'item.completed',
        status: 'done',
        title: 'Read file',
        payload: {},
        createdAt: '2026-09-04T00:00:02.000Z',
        updatedAt: '2026-09-04T00:00:02.000Z',
      }),
    );

    expect(buildChatTimeline(value).map(({ type }) => type)).toEqual([
      'message',
      'turn-fold',
      'message',
    ]);
    const fold = buildChatTimeline(value).find((row) => row.type === 'turn-fold');
    expect(fold?.type === 'turn-fold' ? fold.hidden.map(({ type }) => type) : []).toEqual([
      'message',
      'tool-group',
    ]);
    const expanded = buildChatTimeline(value, { expandedTurnIds: new Set([turnId]) });
    expect(expanded.map(({ type }) => type)).toEqual([
      'message',
      'turn-fold',
      'message',
      'tool-group',
      'message',
    ]);
    expect(expanded.map(({ id }) => id)).toEqual([
      'message:user-1',
      `turn-fold:${turnId}`,
      'message:reasoning-1',
      'tool-group:tool-1',
      'message:assistant-1',
    ]);
    expect(terminalAssistantMessageIds(value.messages)).toEqual(new Set(['assistant-1']));
  });

  test.each([
    ['native', { proposedPlan: true, content: '# Revised plan' }],
    ['tagged', { content: '<proposed_plan>\n# Revised plan\n</proposed_plan>' }],
  ])('keeps a revised %s Plan outside the completed Turn disclosure', (_source, planFields) => {
    const value = snapshot();
    value.messages.push(
      ChatMessageSchema.parse({
        id: 'user-1',
        threadId,
        turnId,
        role: 'user',
        content: 'Revise the plan',
        ordinal: 0,
        status: 'done',
        createdAt: '2026-09-04T00:00:00.000Z',
        updatedAt: '2026-09-04T00:00:00.000Z',
      }),
      ChatMessageSchema.parse({
        id: 'plan-1',
        threadId,
        turnId,
        role: 'assistant',
        ...planFields,
        ordinal: 1,
        status: 'done',
        createdAt: '2026-09-04T00:00:01.000Z',
        updatedAt: '2026-09-04T00:00:01.000Z',
      }),
      ChatMessageSchema.parse({
        id: 'assistant-1',
        threadId,
        turnId,
        role: 'assistant',
        content: 'Plan revised.',
        ordinal: 2,
        status: 'done',
        createdAt: '2026-09-04T00:00:02.000Z',
        updatedAt: '2026-09-04T00:00:02.000Z',
      }),
    );

    const rows = buildChatTimeline(value);
    expect(rows.map(({ id }) => id)).toEqual([
      'message:user-1',
      `turn-fold:${turnId}`,
      'message:assistant-1',
      'message:plan-1',
    ]);
    expect(rows[1]?.type === 'turn-fold' ? rows[1].hidden : []).toEqual([]);
    expect(rows[2]?.type === 'message' ? rows[2].terminal : null).toBe(true);
    expect(rows[3]?.type === 'message' ? rows[3].terminal : null).toBe(false);
  });

  test('keeps an unscoped imported activity outside a completed Turn disclosure', () => {
    const value = snapshot();
    value.messages.push(
      ChatMessageSchema.parse({
        id: 'user-1',
        threadId,
        turnId,
        role: 'user',
        content: 'Work',
        ordinal: 0,
        status: 'done',
        createdAt: '2026-09-04T00:00:00.000Z',
        updatedAt: '2026-09-04T00:00:00.000Z',
      }),
      ChatMessageSchema.parse({
        id: 'assistant-1',
        threadId,
        turnId,
        role: 'assistant',
        content: 'Done',
        ordinal: 2,
        status: 'done',
        createdAt: '2026-09-04T00:00:03.000Z',
        updatedAt: '2026-09-04T00:00:03.000Z',
      }),
    );
    value.activities.push(
      ChatActivitySchema.parse({
        id: 'tool-1',
        threadId,
        ordinal: 1,
        kind: 'tool',
        eventType: 'item.completed',
        status: 'done',
        title: 'Run',
        payload: {},
        createdAt: '2026-09-04T00:00:02.000Z',
        updatedAt: '2026-09-04T00:00:02.000Z',
      }),
    );

    const rows = buildChatTimeline(value);
    expect(rows.map(({ type }) => type)).toEqual(['message', 'tool-group', 'turn-fold', 'message']);
    expect(rows[2]?.type === 'turn-fold' ? rows[2].hidden : []).toEqual([]);
  });

  test('keeps completed Turn duration visible without intermediate output', () => {
    const value = snapshot();
    value.messages.push(
      ChatMessageSchema.parse({
        id: 'user-1',
        threadId,
        turnId,
        role: 'user',
        content: 'Hello',
        ordinal: 0,
        status: 'done',
        createdAt: '2026-09-04T00:00:00.000Z',
        updatedAt: '2026-09-04T00:00:00.000Z',
      }),
      ChatMessageSchema.parse({
        id: 'assistant-1',
        threadId,
        turnId,
        role: 'assistant',
        content: 'Done',
        ordinal: 1,
        status: 'done',
        createdAt: '2026-09-04T00:00:02.000Z',
        updatedAt: '2026-09-04T00:00:02.000Z',
      }),
    );

    const rows = buildChatTimeline(value);
    expect(rows.map(({ type }) => type)).toEqual(['message', 'turn-fold', 'message']);
    expect(rows[1]?.type === 'turn-fold' ? rows[1].durationMs : null).toBe(2_000);
    expect(rows[1]?.type === 'turn-fold' ? rows[1].hidden : []).toEqual([]);
    value.thread = {
      ...value.thread,
      status: 'running',
      activeTurnId: null,
      latestTurn: {
        turnId,
        state: 'done',
        requestedAt: value.messages[0]!.createdAt,
        startedAt: value.messages[0]!.createdAt,
        completedAt: value.messages[1]!.updatedAt,
        assistantMessageId: value.messages[1]!.id,
      },
    };
    const nextUser = ChatMessageSchema.parse({
      id: 'user-2',
      threadId,
      role: 'user',
      content: 'Next',
      ordinal: 2,
      status: 'pending',
      createdAt: '2026-09-04T00:01:00.000Z',
      updatedAt: '2026-09-04T00:01:00.000Z',
    });
    const starting = buildChatTimeline(value, {
      optimisticMessage: nextUser,
      sendStartedAt: nextUser.createdAt,
    });
    expect(starting.slice(0, 3).map(({ type }) => type)).toEqual([
      'message',
      'turn-fold',
      'message',
    ]);
    const working = starting.find((row) => row.type === 'working');
    expect(working?.type === 'working' ? working.startedAt : null).toBe(nextUser.createdAt);
  });

  test('folds trailing task progress without absorbing session-level changes', () => {
    const value = snapshot();
    value.messages.push(
      ChatMessageSchema.parse({
        id: 'user-1',
        threadId,
        turnId,
        role: 'user',
        content: 'Plan',
        ordinal: 0,
        status: 'done',
        createdAt: '2026-09-04T00:00:00.000Z',
        updatedAt: '2026-09-04T00:00:00.000Z',
      }),
      ChatMessageSchema.parse({
        id: 'assistant-1',
        threadId,
        turnId,
        role: 'assistant',
        content: 'Done',
        ordinal: 1,
        status: 'done',
        createdAt: '2026-09-04T00:00:01.000Z',
        updatedAt: '2026-09-04T00:00:01.000Z',
      }),
    );
    value.activities.push(
      ChatActivitySchema.parse({
        id: 'task-plan',
        threadId,
        turnId,
        ordinal: 2,
        kind: 'plan',
        eventType: 'history.plan',
        status: 'done',
        title: 'Task plan',
        payload: { source: 'opencode.todo' },
        steps: [{ id: 'inspect', title: 'Inspect', status: 'completed' }],
        createdAt: '2026-09-04T00:00:02.000Z',
        updatedAt: '2026-09-04T00:00:02.000Z',
      }),
      ChatActivitySchema.parse({
        id: 'session-changes',
        threadId,
        ordinal: 3,
        kind: 'diff',
        eventType: 'history.diff',
        status: 'done',
        title: 'Session changes',
        payload: { type: 'fileChange' },
        createdAt: '2026-09-04T00:00:03.000Z',
        updatedAt: '2026-09-04T00:00:03.000Z',
      }),
    );

    const rows = buildChatTimeline(value);
    expect(rows.map(({ type }) => type)).toEqual(['message', 'turn-fold', 'message', 'tool-group']);
    expect(rows[1]?.type === 'turn-fold' ? rows[1].hidden.map(({ id }) => id) : []).toEqual([
      'activity:task-plan',
    ]);
    expect(
      buildChatTimeline(value, { expandedTurnIds: new Set([turnId]) }).map(({ id }) => id),
    ).toEqual([
      'message:user-1',
      `turn-fold:${turnId}`,
      'activity:task-plan',
      'message:assistant-1',
      'tool-group:session-changes',
    ]);
  });

  test('keeps failed tool activity inside the completed Turn disclosure', () => {
    const value = snapshot();
    value.messages.push(
      ChatMessageSchema.parse({
        id: 'user-1',
        threadId,
        turnId,
        role: 'user',
        content: 'Work',
        ordinal: 0,
        status: 'done',
        createdAt: '2026-09-04T00:00:00.000Z',
        updatedAt: '2026-09-04T00:00:00.000Z',
      }),
      ChatMessageSchema.parse({
        id: 'assistant-1',
        threadId,
        turnId,
        role: 'assistant',
        content: 'Could not finish',
        ordinal: 2,
        status: 'done',
        createdAt: '2026-09-04T00:00:02.000Z',
        updatedAt: '2026-09-04T00:00:02.000Z',
      }),
    );
    value.activities.push(
      ChatActivitySchema.parse({
        id: 'tool-1',
        threadId,
        turnId,
        ordinal: 1,
        kind: 'tool',
        eventType: 'item.completed',
        status: 'failed',
        title: 'Ran command',
        payload: {},
        createdAt: '2026-09-04T00:00:01.000Z',
        updatedAt: '2026-09-04T00:00:01.000Z',
      }),
    );

    const rows = buildChatTimeline(value);
    expect(rows.map(({ type }) => type)).toEqual(['message', 'turn-fold', 'message']);
    expect(rows[1]?.type === 'turn-fold' ? rows[1].hidden.map(({ type }) => type) : []).toEqual([
      'tool-group',
    ]);
  });

  test('formats short and minute-long Turn durations without displaying zero seconds', () => {
    expect(formatChatDuration(2)).toBe('2ms');
    expect(formatChatDuration(2_400)).toBe('2.4s');
    expect(formatChatDuration(128_000)).toBe('2m 8s');
  });

  test('formats and schedules the live Working clock on elapsed-second boundaries', () => {
    expect(formatWorkingDuration(100)).toBe('0s');
    expect(formatWorkingDuration(1_100)).toBe('1s');
    expect(formatWorkingDuration(9_999)).toBe('9s');
    expect(formatWorkingDuration(62_500)).toBe('1m 2s');
    expect(formatWorkingDuration(3_720_000)).toBe('1h 2m');
    expect(workingTimerDelay(100)).toBe(900);
    expect(workingTimerDelay(1_100)).toBe(900);
  });

  test('keeps the completed Turn header above tool activity when no terminal response exists', () => {
    const value = snapshot();
    value.messages.push(
      ChatMessageSchema.parse({
        id: 'user-1',
        threadId,
        turnId,
        role: 'user',
        content: 'Work',
        ordinal: 0,
        status: 'done',
        createdAt: '2026-09-04T00:00:00.000Z',
        updatedAt: '2026-09-04T00:00:00.000Z',
      }),
    );
    value.activities.push(
      ChatActivitySchema.parse({
        id: 'tool-1',
        threadId,
        turnId,
        ordinal: 1,
        kind: 'tool',
        eventType: 'item.completed',
        status: 'failed',
        title: 'Ran command',
        payload: {},
        createdAt: '2026-09-04T00:00:01.000Z',
        updatedAt: '2026-09-04T00:00:01.000Z',
      }),
    );
    value.thread = {
      ...value.thread,
      latestTurn: {
        turnId,
        state: 'failed',
        requestedAt: value.messages[0]!.createdAt,
        startedAt: value.messages[0]!.createdAt,
        completedAt: value.activities[0]!.updatedAt,
        assistantMessageId: null,
      },
    };

    expect(buildChatTimeline(value).map(({ type }) => type)).toEqual([
      'message',
      'turn-fold',
      'tool-group',
    ]);
  });
});

test('writer conflicts are hidden without suppressing unrelated errors', () => {
  const value = snapshot();
  for (const [id, detail] of [
    ['writer', 'thread native already has an active writer'],
    ['network', 'Connection failed'],
  ])
    value.activities.push(
      ChatActivitySchema.parse({
        id,
        threadId,
        turnId,
        kind: 'error',
        eventType: 'turn.failed',
        status: 'failed',
        title: 'Error',
        detail,
        payload: {},
        createdAt: '2026-09-12T00:00:00.000Z',
        updatedAt: '2026-09-12T00:00:00.000Z',
      }),
    );
  expect(buildChatTimeline(value).map((row) => row.id)).toEqual(['activity:network']);
});

test('folds a legacy unscoped completion into its original native tool lifecycle', () => {
  const value = snapshot();
  const at = '2026-09-30T00:00:00.000Z';
  value.messages = [
    ChatMessageSchema.parse({
      id: 'final-background',
      threadId,
      turnId,
      role: 'assistant',
      stream: 'assistant',
      content: 'Finished',
      status: 'done',
      ordinal: 3,
      createdAt: at,
      updatedAt: at,
    }),
  ];
  const original = ChatActivitySchema.parse({
    id: 'original-command',
    threadId,
    turnId,
    logicalTurnId: turnId,
    itemId: 'exec-background',
    toolCallId: 'exec-background',
    ordinal: 1,
    kind: 'tool',
    eventType: 'item.started',
    status: 'resolved',
    title: 'Command',
    payload: {
      toolName: 'commandExecution',
      itemType: 'command',
      action: 'run',
      toolCallId: 'exec-background',
      status: 'stopped',
      data: { params: { threadId: 'native-thread', turnId: 'native-turn' } },
    },
    createdAt: at,
    updatedAt: at,
  });
  const orphan = ChatActivitySchema.parse({
    ...original,
    id: 'orphan-command',
    turnId: undefined,
    logicalTurnId: undefined,
    ordinal: 4,
    eventType: 'item.completed',
    status: 'done',
    payload: { ...original.payload, status: 'completed', exitCode: 0 },
  });
  value.activities = [original, orphan];
  const rows = buildChatTimeline(value);
  expect(rows.map((row) => row.type)).toEqual(['turn-fold', 'message']);
  const fold = rows.find((row) => row.type === 'turn-fold');
  const group =
    fold?.type === 'turn-fold' ? fold.hidden.find((row) => row.type === 'tool-group') : undefined;
  expect(group?.type === 'tool-group' ? group.values : []).toMatchObject([
    { id: original.id, turnId, status: 'done' },
  ]);
  expect(orphan.turnId).toBeUndefined();
  value.activities = [
    original,
    {
      ...orphan,
      payload: {
        ...orphan.payload,
        data: { params: { threadId: 'native-thread', turnId: 'unrelated-turn' } },
      },
    },
  ];
  expect(buildChatTimeline(value).map((row) => row.type)).toEqual([
    'turn-fold',
    'message',
    'tool-group',
  ]);
});

test('incremental projection preserves settled rows and falls back for structural changes', async () => {
  const { createChatTimelineProjector } =
    await import('../src/renderer/features/chat/chat-timeline-projector');
  const project = createChatTimelineProjector();
  let value = snapshot('running');
  value.messages = [
    ChatMessageSchema.parse({
      id: 'live',
      threadId,
      turnId,
      role: 'assistant',
      stream: 'assistant',
      content: 'prefix',
      ordinal: 1,
      status: 'streaming',
      createdAt: value.thread.createdAt,
      updatedAt: value.thread.updatedAt,
    }),
  ];
  const initial = project(value);
  const metadata = {
    ...value,
    thread: { ...value.thread, title: 'Changed title', draft: 'draft' },
  };
  expect(project(metadata)).toBe(initial);
  for (const content of [
    'prefix appended',
    'prefix appended\n<proposed_plan>plan</proposed_plan>',
    'replacement',
  ]) {
    value = { ...value, messages: [{ ...value.messages[0]!, content }] };
    const projected = project(value);
    expect(projected).toEqual(buildChatTimeline(value));
    expect(projected[0]).toBe(initial[0]);
  }
});
