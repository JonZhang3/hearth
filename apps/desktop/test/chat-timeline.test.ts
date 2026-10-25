import { describe, expect, test } from 'bun:test';
import { createChatTimelineProjector } from '../src/renderer/features/chat/chat-timeline-projector';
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
  activeChatTaskPlans,
  turnHasProgress,
  updateChatToolGroupDisclosure,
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

  test.each(['done', 'failed', 'resolved'] as const)(
    'hides thinking during automatic compaction and restores it after %s',
    (status) => {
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

      const project = createChatTimelineProjector();
      expect(project(value).map(({ type }) => type)).toEqual(['working', 'activity']);
      expect(
        buildChatTimeline(value).find(
          (row) => row.type === 'activity' && row.value.kind === 'compaction',
        ),
      ).toMatchObject({ value: { turnId } });
      const settled = {
        ...value,
        activities: value.activities.map((activity) => ({ ...activity, status })),
      };
      expect(project(settled).at(-1)?.type).toBe('thinking');
    },
  );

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
    // A stale running call remains accessible even after the thread settles.
    expect(buildChatTimeline(value).filter((row) => row.type === 'tool-group')).toHaveLength(1);
    expect(first[0]?.id).toBe(`turn-fold:${turnId}`);
  });

  test('keeps full history while previewing only unfinished calls', () => {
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
    ).toEqual(['second', 'third']);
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
    expect(hiddenGroup).toBeUndefined();
    expect(folded.find((row) => row.id === groupId)?.type).toBe('tool-group');
    expect(hiddenGroup?.type === 'tool-group' ? hiddenGroup.previewValues : []).toEqual([]);
  });

  test('closes completed previews before later Turn output arrives', () => {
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
    expect(previewIds()).toEqual([]);

    value.activities = [tool('first', 1, 'done'), tool('second', 2, 'running')];
    expect(previewIds()).toEqual(['second']);

    value.activities = [tool('first', 1, 'done'), tool('second', 2, 'done')];
    expect(previewIds()).toEqual([]);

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

  test('keeps the active task list in the Timeline', () => {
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

    expect(buildChatTimeline(value).map(({ type }) => type)).toEqual([
      'message',
      'working',
      'activity',
      'thinking',
    ]);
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

  test('keeps a trailing indicator through response, reasoning and tool transitions', () => {
    const value = snapshot('running');
    const at = '2026-09-04T00:00:00.000Z';
    const response = ChatMessageSchema.parse({
      id: 'response',
      threadId,
      turnId,
      ordinal: 1,
      role: 'assistant',
      content: '',
      status: 'streaming',
      createdAt: at,
      updatedAt: at,
    });
    value.messages = [response];
    const project = createChatTimelineProjector();
    const thinking = () =>
      project({ ...value, messages: [...value.messages] }, { turnProgress: true }).filter(
        (row) => row.type === 'thinking',
      );
    expect(thinking()).toHaveLength(1);

    value.messages = [{ ...response, content: 'Checking the project' }];
    expect(thinking()).toHaveLength(0);
    value.messages = [{ ...value.messages[0]!, status: 'done' }];
    expect(thinking()).toHaveLength(1);

    value.messages.push({
      ...response,
      id: 'reasoning',
      ordinal: 2,
      stream: 'reasoning',
      content: 'Inspect files',
    });
    expect(thinking()).toHaveLength(0);
    value.messages = value.messages.map((message) => ({ ...message, status: 'done' }));
    expect(thinking()).toHaveLength(1);
    value.activities = [
      ChatActivitySchema.parse({
        id: 'tool',
        threadId,
        turnId,
        ordinal: 3,
        kind: 'tool',
        title: 'Read',
        eventType: 'tool.started',
        status: 'running',
        payload: {},
        createdAt: at,
        updatedAt: at,
      }),
    ];
    const rows = project({ ...value, messages: [...value.messages] }, { turnProgress: true });
    expect(rows.at(-1)?.type).toBe('thinking');
    expect(rows.some((row) => row.type === 'tool-group')).toBe(true);
    expect(thinking()).toHaveLength(1);

    value.messages.push({
      ...response,
      id: 'next-response',
      ordinal: 4,
      content: 'Found the entry point',
    });
    expect(thinking()).toHaveLength(0);
    value.messages = value.messages.map((message) => ({ ...message, status: 'done' }));
    expect(thinking()).toHaveLength(1);
    value.thread = { ...value.thread, status: 'idle', activeTurnId: null, latestTurn: null };
    expect(thinking()).toHaveLength(0);
  });

  test('does not let an earlier physical Turn suppress a continuation indicator', () => {
    const value = snapshot('running');
    const at = '2026-09-04T00:00:00.000Z';
    value.messages = [
      ChatMessageSchema.parse({
        id: 'old-response',
        threadId,
        turnId,
        logicalTurnId: turnId,
        ordinal: 1,
        role: 'assistant',
        content: 'Earlier response',
        status: 'streaming',
        createdAt: at,
        updatedAt: at,
      }),
    ];
    value.thread.activeTurnId = TurnIdSchema.parse('continuation');
    expect(buildChatTimeline(value).at(-1)?.type).toBe('thinking');
  });

  test('updates the waiting label when only the logical Turn phase changes', () => {
    const value = snapshot('running');
    const project = createChatTimelineProjector();
    const projectPhase = (
      phase: 'provider-running' | 'waiting-agents' | 'continuation-running' | 'stopping',
    ) =>
      project({
        ...value,
        thread: { ...value.thread, agentTurn: { logicalTurnId: turnId, phase } },
      }).find((row) => row.type === 'thinking');

    const initial = projectPhase('provider-running');
    expect(initial).toMatchObject({ status: 'thinking' });
    expect(projectPhase('waiting-agents')).toMatchObject({ status: 'waitingForAgents' });
    expect(projectPhase('continuation-running')).toMatchObject({ status: 'thinking' });
    expect(projectPhase('stopping')).toMatchObject({ status: 'stopping' });
    expect(projectPhase('stopping')).toBe(projectPhase('stopping'));
    expect(
      project({ ...value, thread: { ...value.thread, status: 'interrupted' } }).some(
        (row) => row.type === 'thinking',
      ),
    ).toBe(false);
  });

  test('keeps explicit lifecycle feedback visible while streamed output settles', () => {
    const value = snapshot('running');
    value.messages = [
      ChatMessageSchema.parse({
        id: 'buffered-response',
        threadId,
        turnId,
        ordinal: 1,
        role: 'assistant',
        content: 'Working',
        status: 'streaming',
        createdAt: value.thread.createdAt,
        updatedAt: value.thread.updatedAt,
      }),
    ];
    for (const phase of ['waiting-agents', 'stopping'] as const) {
      value.thread = { ...value.thread, agentTurn: { logicalTurnId: turnId, phase } };
      expect(buildChatTimeline(value).at(-1)).toMatchObject({
        type: 'thinking',
        status: phase === 'stopping' ? 'stopping' : 'waitingForAgents',
      });
    }
  });

  test.each([false, true])(
    'keeps a user stop at the Turn tail across later sends, output=%s',
    (output) => {
      const value = snapshot();
      const at = value.thread.createdAt;
      value.messages = [
        ChatMessageSchema.parse({
          id: 'user',
          threadId,
          turnId,
          role: 'user',
          content: 'Hello',
          ordinal: 0,
          status: 'done',
          createdAt: at,
          updatedAt: at,
        }),
      ];
      if (output)
        value.messages.push(
          ChatMessageSchema.parse({
            id: 'partial',
            threadId,
            turnId,
            role: 'assistant',
            content: 'Partial plan',
            ordinal: 1,
            proposedPlan: true,
            interrupted: true,
            status: 'done',
            createdAt: at,
            updatedAt: at,
          }),
        );
      value.activities = [
        ChatActivitySchema.parse({
          id: 'stop',
          threadId,
          turnId,
          ordinal: 2,
          kind: 'status',
          eventType: 'chat.turn.stopped',
          status: 'done',
          title: 'Stopped by user',
          payload: { durationMs: 2000 },
          createdAt: at,
          updatedAt: at,
        }),
        ChatActivitySchema.parse({
          id: 'tasks',
          threadId,
          turnId,
          ordinal: 1,
          kind: 'plan',
          eventType: 'plan.updated',
          status: 'done',
          title: 'Tasks',
          payload: {},
          steps: [{ id: 'read', title: 'Read', status: 'completed' }],
          createdAt: at,
          updatedAt: at,
        }),
      ];
      if (!output) value.activities = value.activities.slice(0, 1);
      const project = createChatTimelineProjector();
      const rows = project(value, { turnProgress: true });
      expect(rows[1]).toMatchObject({ durationMs: 2000 });
      expect(rows.at(-1)).toMatchObject({ type: 'activity', value: { id: 'stop' } });
      if (output)
        expect(rows.find((row) => row.id === 'message:partial')).toMatchObject({
          suppressInterruption: true,
        });
      const continued = {
        ...value,
        thread: {
          ...value.thread,
          status: 'running' as const,
          activeTurnId: TurnIdSchema.parse('next'),
        },
        messages: [
          ...value.messages,
          ChatMessageSchema.parse({
            id: 'next-user',
            threadId,
            turnId: 'next',
            role: 'user',
            content: 'Continue',
            ordinal: 3,
            status: 'done',
            createdAt: at,
            updatedAt: at,
          }),
        ],
      };
      const nextRows = project(continued, { turnProgress: true });
      expect(nextRows.findIndex((row) => row.id === 'activity:stop')).toBeLessThan(
        nextRows.findIndex((row) => row.id === 'message:next-user'),
      );
      expect(nextRows.filter((row) => row.id === 'activity:stop')).toHaveLength(1);
      expect(nextRows[1]).toMatchObject({ durationMs: 2000 });
    },
  );

  test('fast stops retain their own header without changing the preceding completed Turn', () => {
    const value = snapshot();
    const at = value.thread.createdAt;
    value.thread.latestTurn = {
      turnId,
      state: 'done',
      requestedAt: at,
      startedAt: at,
      completedAt: '2026-09-04T00:00:06.000Z',
      assistantMessageId: null,
    };
    value.messages = [
      ChatMessageSchema.parse({
        id: 'old-user',
        threadId,
        turnId,
        role: 'user',
        content: 'Old',
        ordinal: 0,
        status: 'done',
        createdAt: at,
        updatedAt: at,
      }),
      ChatMessageSchema.parse({
        id: 'old-answer',
        threadId,
        turnId,
        role: 'assistant',
        content: 'Answer',
        ordinal: 1,
        status: 'done',
        createdAt: at,
        updatedAt: at,
      }),
      ChatMessageSchema.parse({
        id: 'fast-user',
        threadId,
        role: 'user',
        content: 'Hello',
        ordinal: 2,
        status: 'done',
        createdAt: at,
        updatedAt: at,
      }),
    ];
    value.activities = [
      ChatActivitySchema.parse({
        id: 'fast-stop',
        threadId,
        ordinal: 3,
        kind: 'status',
        eventType: 'chat.turn.stopped',
        status: 'done',
        title: 'Stopped by user',
        payload: { durationMs: 1234 },
        createdAt: at,
        updatedAt: at,
      }),
    ];
    const rows = buildChatTimeline(value);
    expect(rows.find((row) => row.type === 'turn-fold')).toMatchObject({
      turnId,
      durationMs: 6000,
    });
    expect(rows.slice(-3).map((row) => row.type)).toEqual(['message', 'worked', 'activity']);
    expect(rows.at(-2)).toMatchObject({ durationMs: 1234 });
    expect(buildChatTimeline(JSON.parse(JSON.stringify(value))).at(-2)).toMatchObject({
      durationMs: 1234,
    });
  });

  test('stopped Turn header uses click time instead of later Provider teardown time', () => {
    const value = snapshot();
    const at = value.thread.createdAt;
    value.thread.latestTurn = {
      turnId,
      state: 'interrupted',
      requestedAt: at,
      startedAt: at,
      completedAt: '2026-09-04T00:00:12.000Z',
      assistantMessageId: null,
    };
    value.messages = [
      ChatMessageSchema.parse({
        id: 'user',
        threadId,
        turnId,
        role: 'user',
        content: 'Hello',
        ordinal: 0,
        status: 'done',
        createdAt: at,
        updatedAt: at,
      }),
    ];
    value.activities = [
      ChatActivitySchema.parse({
        id: 'stop',
        threadId,
        turnId,
        ordinal: 1,
        kind: 'status',
        eventType: 'chat.turn.stopped',
        status: 'done',
        title: 'Stopped by user',
        payload: { durationMs: 8123 },
        createdAt: at,
        updatedAt: at,
      }),
    ];
    const rows = buildChatTimeline(value);
    expect(rows.map((row) => row.type)).toEqual(['message', 'turn-fold', 'activity']);
    expect(rows[1]).toMatchObject({ durationMs: 8123 });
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
      'tool-group',
    ]);
    const expanded = buildChatTimeline(value, { expandedTurnIds: new Set([turnId]) });
    expect(expanded.map(({ type }) => type)).toEqual([
      'message',
      'turn-fold',
      'tool-group',
      'message',
    ]);
    expect(expanded.map(({ id }) => id)).toEqual([
      'message:user-1',
      `turn-fold:${turnId}`,
      'message:reasoning-1',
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

  test('keeps trailing task progress visible without absorbing session-level changes', () => {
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
    expect(rows.map(({ type }) => type)).toEqual([
      'message',
      'turn-fold',
      'message',
      'activity',
      'tool-group',
    ]);
    expect(rows[1]?.type === 'turn-fold' ? rows[1].hidden.map(({ id }) => id) : []).toEqual([]);
    expect(
      buildChatTimeline(value, { expandedTurnIds: new Set([turnId]) }).map(({ id }) => id),
    ).toEqual([
      'message:user-1',
      `turn-fold:${turnId}`,
      'message:assistant-1',
      'activity:task-plan',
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
    expect(formatChatDuration(59_600)).toBe('1m');
  });

  test.each([
    [60_000, '1m'],
    [3_599_000, '59m 59s'],
    [3_600_000, '1h'],
    [3_660_000, '1h 1m'],
    [7_770_000, '2h 9m'],
    [90_060_000, '25h 1m'],
  ] as const)('keeps live and completed duration units consistent at %i ms', (duration, label) => {
    expect(formatWorkingDuration(duration)).toBe(label);
    expect(formatChatDuration(duration)).toBe(label);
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

  test.each([false, true])(
    'keeps the completed Turn header above tool activity without a terminal response (trailing error: %s)',
    (trailingError) => {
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
      if (trailingError)
        value.activities.push(
          ChatActivitySchema.parse({
            ...value.activities[0]!,
            id: 'error-1',
            ordinal: 2,
            kind: 'error',
            eventType: 'turn.failed',
            title: 'Provider disconnected',
            detail: 'Connection lost',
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
        ...(trailingError ? ['activity'] : []),
      ]);
    },
  );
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

/** Exercises streaming boundaries with real contract defaults, including absent phase metadata. */
describe('live work disclosure', () => {
  const at = '2026-10-05T00:00:00.000Z';
  const message = (id: string, ordinal: number, extra = {}) =>
    ChatMessageSchema.parse({
      id,
      threadId,
      turnId,
      ordinal,
      role: 'assistant',
      content: id,
      status: 'streaming',
      createdAt: at,
      updatedAt: at,
      ...extra,
    });
  const tool = (id: string, ordinal: number, extra = {}) =>
    ChatActivitySchema.parse({
      id,
      threadId,
      turnId,
      ordinal,
      kind: 'tool',
      title: 'Run',
      eventType: 'item.updated',
      status: 'done',
      payload: {
        toolName: 'commandExecution',
        itemType: 'command',
        action: 'run',
        status: 'completed',
      },
      createdAt: at,
      updatedAt: at,
      ...extra,
    });
  const fixture = () => {
    const value = snapshot('running');
    value.activities = [tool('first', 1)];
    value.messages = [message('prose', 2)];
    return value;
  };
  const settle = (value: ChatThreadSnapshot) => {
    value.thread.status = 'idle';
    value.thread.activeTurnId = null;
    value.thread.latestTurn = {
      ...value.thread.latestTurn!,
      state: 'done',
      completedAt: at,
    };
    value.messages = value.messages.map((message) => ({ ...message, status: 'done' }));
    return value;
  };
  test.each([undefined, 'commentary', 'final_answer'])(
    'keeps all work visible during %s prose',
    (phase) => {
      const value = fixture();
      value.messages = [message('prose', 2, { phase })];
      const rows = buildChatTimeline(value);
      expect(rows.map((row) => row.type)).toEqual(['working', 'tool-group', 'message']);
      expect(rows[1]).toMatchObject({ id: 'tool-group:first', live: false, previewValues: [] });
      expect(buildChatTimeline(value, { disclosureIds: new Set([`collapsed:${turnId}`]) })).toEqual(
        rows,
      );
    },
  );
  test('keeps logical continuation work visible while prior turns remain folded', () => {
    const value = fixture();
    const continuationId = TurnIdSchema.parse('continuation');
    const priorId = TurnIdSchema.parse('prior-turn');
    value.thread.activeTurnId = continuationId;
    value.thread.agentTurn = { logicalTurnId: turnId, phase: 'continuation-running' };
    value.thread.latestTurn = { ...value.thread.latestTurn!, turnId: continuationId };
    value.activities[0] = tool('first', 3);
    value.activities.unshift(tool('prior-tool', 0, { turnId: priorId }));
    value.messages.unshift(message('prior-answer', 1, { turnId: priorId, status: 'done' }));
    value.messages[1] = message('prose', 4, {
      turnId: continuationId,
      logicalTurnId: turnId,
      status: 'done',
    });
    const rows = buildChatTimeline(value);
    expect(rows.filter((row) => row.type === 'turn-fold').map((row) => row.turnId)).toEqual([
      priorId,
    ]);
    expect(rows.find((row) => row.type === 'tool-group')).toMatchObject({ id: 'tool-group:first' });
    expect(rows.some((row) => row.type === 'message' && row.value.id === 'prose')).toBe(true);
  });
  test.each([
    { content: '' },
    { stream: 'reasoning' },
    { proposedPlan: true },
    { content: '<proposed_plan>unfinished' },
  ])('does not treat non-prose as an answer: %j', (extra) => {
    const value = fixture();
    value.messages = [message('prose', 2, extra)];
    expect(buildChatTimeline(value).some((row) => row.type === 'turn-fold')).toBe(false);
  });
  test('running tools, reasoning and late approval remain visible', () => {
    const value = fixture();
    value.activities = [tool('first', 1, { status: 'running' })];
    expect(buildChatTimeline(value).some((row) => row.type === 'turn-fold')).toBe(false);
    value.activities = [tool('first', 1)];
    value.messages.unshift(message('thinking', 0, { stream: 'reasoning' }));
    expect(buildChatTimeline(value).some((row) => row.type === 'turn-fold')).toBe(false);
    value.messages = [message('prose', 2)];
    value.pendingInteractions = [tool('approval', 3, { kind: 'approval', status: 'pending' })];
    expect(buildChatTimeline(value).some((row) => row.type === 'turn-fold')).toBe(false);
  });
  test.each(['tool-group:first', 'first', 'reading:tool-group:first', 'first:command-action:0'])(
    'protects settled reading state %s and respects an explicit outer collapse',
    (id) => {
      const value = settle(fixture());
      value.activities[0]!.payload.data = {
        item: { commandActions: [{ type: 'read', path: 'a.ts', command: 'cat a.ts' }] },
      };
      const options = { disclosureIds: new Set([id]) };
      expect(buildChatTimeline(value, options).some((row) => row.type === 'tool-group')).toBe(true);
      options.disclosureIds.add(`collapsed:${turnId}`);
      expect(buildChatTimeline(value, options).some((row) => row.type === 'tool-group')).toBe(
        false,
      );
    },
  );
  test('a collapsed group does not retain its previously opened detail', () => {
    const value = settle(fixture());
    const group = buildChatTimeline(value, { disclosureIds: new Set(['first']) }).find(
      (row) => row.type === 'tool-group',
    )!;
    if (group.type !== 'tool-group') throw new Error('Expected work group');
    const disclosureIds = updateChatToolGroupDisclosure(new Set(['first']), group, false);
    expect(disclosureIds.has('first')).toBe(false);
    expect(
      buildChatTimeline(value, { disclosureIds }).some((row) => row.type === 'tool-group'),
    ).toBe(false);
  });
  test.each(['done', 'failed'] as const)(
    'retains a reopened detail in a collapsed group after %s and prose',
    (status) => {
      const value = settle(fixture());
      value.activities[0]!.status = status;
      const disclosureIds = new Set(['first', 'collapsed:tool-group:first']);
      expect(
        buildChatTimeline(value, { disclosureIds }).some((row) => row.type === 'tool-group'),
      ).toBe(true);
      disclosureIds.delete('first');
      expect(
        buildChatTimeline(value, { disclosureIds }).some((row) => row.type === 'tool-group'),
      ).toBe(false);
    },
  );
  test('reasoning joins work without inflating tool counts or changing archive identity', () => {
    const value = fixture();
    value.messages = [message('thought', 2, { stream: 'reasoning', status: 'done' })];
    value.activities.push(tool('second', 3));
    const live = buildChatTimeline(value).find((row) => row.type === 'tool-group')!;
    expect(live).toMatchObject({
      id: 'tool-group:first',
      members: [{ id: 'activity:first' }, { id: 'message:thought' }, { id: 'activity:second' }],
      summary: { actions: [{ action: 'run', count: 2 }] },
    });
    value.messages.push(message('answer', 4));
    expect(buildChatTimeline(value).find((row) => row.type === 'tool-group')?.id).toBe(live.id);
    expect(buildChatTimeline(value).some((row) => row.type === 'turn-fold')).toBe(false);
    value.thread.status = 'idle';
    value.messages[1] = { ...value.messages[1]!, status: 'done' };
    const archived = buildChatTimeline(value).find((row) => row.type === 'turn-fold')!;
    expect(archived.type === 'turn-fold' && archived.hidden[0]?.id).toBe(live.id);
  });
  test('keeps a leading reasoning row key when a tool arrives', () => {
    const value = fixture();
    value.activities = [];
    value.messages = [message('thought', 0, { stream: 'reasoning' })];
    const before = buildChatTimeline(value).find((row) => row.type === 'message')!;
    value.activities = [tool('first', 1)];
    expect(buildChatTimeline(value).find((row) => row.type === 'tool-group')?.id).toBe(before.id);
  });
  test('all messages and groups survive new work, text appends and turn completion', async () => {
    const { createChatTimelineProjector } =
      await import('../src/renderer/features/chat/chat-timeline-projector');
    const project = createChatTimelineProjector();
    let value = fixture();
    value.activities.push(tool('second', 3, { status: 'running' }));
    expect(project(value).map((row) => row.type)).toEqual([
      'working',
      'tool-group',
      'message',
      'tool-group',
    ]);
    value = {
      ...value,
      activities: value.activities.map((activity) => ({ ...activity, status: 'done' })),
      messages: [...value.messages, message('next', 4)],
    };
    expect(project(value)).toEqual(buildChatTimeline(value));
    expect(project(value).map((row) => row.type)).toEqual([
      'working',
      'tool-group',
      'message',
      'tool-group',
      'message',
    ]);
    value = {
      ...value,
      messages: [value.messages[0]!, { ...value.messages[1]!, content: 'next token' }],
    };
    expect(project(value)).toEqual(buildChatTimeline(value));
    value = settle({ ...value, thread: { ...value.thread } });
    const settled = project(value);
    expect(settled).toEqual(buildChatTimeline(value));
    expect(settled.map((row) => row.type)).toEqual(['turn-fold', 'message']);
    expect(settled[0]).toMatchObject({
      hidden: [{ id: 'tool-group:first' }, { id: 'message:prose' }, { id: 'tool-group:second' }],
      expanded: false,
    });
  });
  test('errors leave every live work segment visible', () => {
    const value = fixture();
    value.activities.push(tool('error', 2, { kind: 'error', status: 'failed' }), tool('second', 3));
    value.messages = [message('prose', 4)];
    const rows = buildChatTimeline(value);
    expect(rows.map((row) => row.type)).toEqual([
      'working',
      'tool-group',
      'activity',
      'tool-group',
      'message',
    ]);
  });
  test('parallel completions leave history intact and remove settled previews', () => {
    const value = fixture();
    value.messages = [];
    value.activities = [
      tool('first', 1, { status: 'running' }),
      tool('second', 2, { status: 'running' }),
    ];
    for (const statuses of [
      ['running', 'done'],
      ['done', 'done'],
      ['done', 'failed'],
    ] as const) {
      value.activities = value.activities.map((activity, index) => ({
        ...activity,
        status: statuses[index]!,
      }));
      const group = buildChatTimeline(value).find((row) => row.type === 'tool-group')!;
      expect(group.type === 'tool-group' && group.live).toBe(statuses[0] === 'running');
      expect(
        group.type === 'tool-group' && group.previewValues.map((activity) => activity.id),
      ).toEqual(statuses[0] === 'running' ? ['first'] : []);
      expect(group.type === 'tool-group' && group.values.map(({ id }) => id)).toEqual([
        'first',
        'second',
      ]);
    }
    value.activities.push(tool('third', 3, { status: 'running' }));
    expect(buildChatTimeline(value).find((row) => row.type === 'tool-group')).toMatchObject({
      live: true,
      previewValues: [{ id: 'third' }],
    });
  });
  test('prose cannot close the current phase while a tool is still running', () => {
    const value = fixture();
    value.activities.push(tool('second', 2, { status: 'running' }));
    value.messages = [message('prose', 3)];
    expect(buildChatTimeline(value).find((row) => row.type === 'tool-group')).toMatchObject({
      live: true,
      previewValues: [{ id: 'second' }],
    });
    value.activities = value.activities.map((activity) => ({ ...activity, status: 'done' }));
    const rows = buildChatTimeline(value, { expandedTurnIds: new Set([turnId]) });
    expect(rows.find((row) => row.type === 'tool-group')).toMatchObject({
      live: false,
      previewValues: [],
    });
  });
  test('new phases retain only unfinished calls in earlier automatic groups', () => {
    const value = fixture();
    value.messages = [];
    value.activities = [tool('finished', 1), tool('background', 2, { status: 'running' })];
    const before = buildChatTimeline(value);
    value.activities.push(
      tool('boundary', 3, { kind: 'warning' }),
      tool('new', 4, { status: 'running' }),
    );
    const rows = reconcileChatTimeline(before, buildChatTimeline(value));
    const groups = rows.filter((row) => row.type === 'tool-group');
    expect(groups[0]).toMatchObject({ live: false, previewValues: [{ id: 'background' }] });
    expect(groups[1]).toMatchObject({ live: true, previewValues: [{ id: 'new' }] });
    value.activities[1] = { ...value.activities[1]!, status: 'done' };
    expect(buildChatTimeline(value).find((row) => row.type === 'tool-group')).toMatchObject({
      live: false,
      previewValues: [],
    });
  });
  test('phase transitions invalidate reconciled rows even when visible calls are unchanged', () => {
    const value = fixture();
    value.messages = [];
    value.activities = [tool('first', 1, { status: 'running' })];
    const before = buildChatTimeline(value);
    const previous = before.find((row) => row.type === 'tool-group');
    value.activities.push(
      tool('boundary', 2, { kind: 'warning' }),
      tool('second', 3, { status: 'running' }),
    );
    const next = reconcileChatTimeline(before, buildChatTimeline(value)).find(
      (row) => row.type === 'tool-group',
    );
    expect(next).not.toBe(previous);
    expect(next).toMatchObject({ live: false, previewValues: [{ id: 'first' }] });
  });
  test('closing a group clears every nested disclosure and leaves other groups unchanged', () => {
    const value = fixture();
    value.messages = [message('thought', 2, { stream: 'reasoning', status: 'done' })];
    value.activities.push(tool('command', 3));
    const group = buildChatTimeline(value).find((row) => row.type === 'tool-group')!;
    if (group.type !== 'tool-group') throw new Error('Expected work group');
    const original = new Set([
      group.id,
      `reading:${group.id}`,
      `held:${group.id}:activity:first`,
      'first',
      'command:command-action:0',
      'command:command-action:99',
      'reasoning:thought',
      'other-tool',
      'other-tool:command-action:0',
      'reasoning:other',
      'tool-group:other',
    ]);
    const closed = updateChatToolGroupDisclosure(original, group, false);
    expect([...closed].sort()).toEqual(
      [
        `collapsed:${group.id}`,
        'other-tool',
        'other-tool:command-action:0',
        'reasoning:other',
        'tool-group:other',
      ].sort(),
    );
    expect(original.has('first')).toBe(true);
    const reopened = updateChatToolGroupDisclosure(closed, group, true);
    expect(reopened.has(group.id)).toBe(true);
    expect(reopened.has(`collapsed:${group.id}`)).toBe(false);
    expect(reopened.has('first')).toBe(false);
    expect(reopened.has('command:command-action:0')).toBe(false);
    expect(reopened.has('reasoning:thought')).toBe(false);
  });
  test.each([100, 500, 1000])('summarizes %s calls without changing action counts', (count) => {
    const value = fixture();
    value.messages = [];
    value.activities = Array.from({ length: count }, (_, index) => tool(`call-${index}`, index));
    const row = buildChatTimeline(value).find((row) => row.type === 'tool-group');
    expect(row).toMatchObject({ summary: { actions: [{ action: 'run', count }] } });
  });
});

test('turn agent records remain clickable rows and summaries follow the final answer before the next user', () => {
  const value = snapshot('idle');
  const time = '2026-09-04T00:00:00.000Z';
  value.messages = [
    ChatMessageSchema.parse({
      id: 'first-user',
      threadId,
      turnId,
      ordinal: 0,
      role: 'user',
      content: 'Start tasks',
      status: 'done',
      createdAt: time,
      updatedAt: time,
    }),
    ChatMessageSchema.parse({
      id: 'answer',
      threadId,
      turnId,
      ordinal: 2,
      role: 'assistant',
      content: 'Done',
      status: 'done',
      createdAt: time,
      updatedAt: time,
    }),
    ChatMessageSchema.parse({
      id: 'second-user',
      threadId,
      turnId: 'next-turn',
      ordinal: 4,
      role: 'user',
      content: 'Next',
      status: 'done',
      createdAt: time,
      updatedAt: time,
    }),
  ];
  value.activities = [
    ChatActivitySchema.parse({
      id: 'run',
      threadId,
      turnId,
      ordinal: 1,
      kind: 'status',
      eventType: 'chat.agent.execution',
      status: 'done',
      title: 'Task',
      payload: {},
      createdAt: time,
      updatedAt: time,
    }),
    ChatActivitySchema.parse({
      id: 'summary',
      threadId,
      turnId,
      ordinal: 3,
      kind: 'status',
      eventType: 'chat.agent.summary',
      status: 'done',
      title: 'Agents',
      payload: { executions: [] },
      createdAt: time,
      updatedAt: time,
    }),
  ];
  let rows = buildChatTimeline(value);
  expect(rows.findIndex((row) => row.id === 'activity:summary')).toBeGreaterThan(
    rows.findIndex((row) => row.id === 'message:answer'),
  );
  expect(rows.findIndex((row) => row.id === 'activity:summary')).toBeLessThan(
    rows.findIndex((row) => row.id === 'message:second-user'),
  );
  const fold = rows.find((row) => row.type === 'turn-fold');
  expect(
    fold?.type === 'turn-fold' && fold.hidden.some((row) => row.id === 'activity:summary'),
  ).toBe(false);
  rows = buildChatTimeline(value, { expandedTurnIds: new Set([turnId]) });
  expect(rows.some((row) => row.id === 'activity:run' && row.type === 'activity')).toBe(true);
});

test('running agent entries are never hidden behind prose or counted as ordinary tool calls', () => {
  const value = snapshot('running');
  const time = '2026-09-04T00:00:00.000Z';
  value.messages = [
    ChatMessageSchema.parse({
      id: 'summary-prose',
      threadId,
      turnId,
      ordinal: 2,
      role: 'assistant',
      content: 'Waiting for the child',
      status: 'done',
      createdAt: time,
      updatedAt: time,
    }),
  ];
  value.activities = [
    ChatActivitySchema.parse({
      id: 'run',
      threadId,
      turnId,
      ordinal: 1,
      kind: 'status',
      eventType: 'chat.agent.execution',
      status: 'running',
      title: 'Task',
      payload: {},
      createdAt: time,
      updatedAt: time,
    }),
  ];
  const rows = buildChatTimeline(value);
  expect(rows.some((row) => row.id === 'activity:run')).toBe(true);
  expect(rows.some((row) => row.type === 'tool-group')).toBe(false);
  expect(
    rows.some((row) => row.type === 'activity' && row.value.eventType === 'chat.agent.summary'),
  ).toBe(false);
});

test('backfilled agent entries sharing the turn boundary follow their user message', () => {
  const value = snapshot('idle');
  const at = '2026-01-01T00:00:00.000Z';
  value.messages = [
    ChatMessageSchema.parse({
      id: 'owner',
      threadId,
      turnId,
      ordinal: 0,
      role: 'user',
      content: 'Task',
      status: 'done',
      createdAt: at,
      updatedAt: at,
    }),
  ];
  value.activities = [
    ChatActivitySchema.parse({
      id: 'agent-entry',
      threadId,
      turnId,
      ordinal: 0,
      kind: 'status',
      eventType: 'chat.agent.execution',
      title: 'Agent',
      status: 'done',
      payload: {},
      createdAt: at,
      updatedAt: at,
    }),
  ];
  const rows = buildChatTimeline(value);
  expect(rows.findIndex((row) => row.id === 'message:owner')).toBeLessThan(
    rows.findIndex((row) => row.id === 'activity:agent-entry'),
  );
});

test('child details show fallback agent summaries without duplicating parent notifications', () => {
  const value = snapshot();
  value.messages = [
    ChatMessageSchema.parse({
      id: 'child-summary',
      threadId,
      ordinal: 0,
      role: 'assistant',
      source: 'agent-notification',
      stream: 'assistant',
      content: 'Child result',
      status: 'done',
      createdAt: value.thread.createdAt,
      updatedAt: value.thread.updatedAt,
    }),
  ];
  expect(buildChatTimeline(value)).toEqual([]);
  expect(buildChatTimeline(value, { includeAgentNotifications: true })).toMatchObject([
    { type: 'message', value: { content: 'Child result' } },
  ]);
});

test('child details hide nested agent hand-backs while retaining assistant summaries', () => {
  const value = snapshot();
  const notification = ChatMessageSchema.parse({
    id: 'nested-handback',
    threadId,
    ordinal: 0,
    role: 'user',
    source: 'agent-notification',
    stream: 'assistant',
    content:
      '<hearth-system>\n{"kind":"agent-notification","agent":"Nested child","outcome":"finished","report":"Internal hand-back"}\n</hearth-system>',
    status: 'done',
    createdAt: value.thread.createdAt,
    updatedAt: value.thread.updatedAt,
  });
  value.messages = [notification];
  expect(buildChatTimeline(value, { includeAgentNotifications: true })).toEqual([]);
  value.messages.push(
    ChatMessageSchema.parse({
      ...notification,
      id: 'child-summary',
      ordinal: 1,
      role: 'assistant',
      content: 'Visible child result',
    }),
  );
  expect(buildChatTimeline(value)).toEqual([]);
  const rows = buildChatTimeline(value, { includeAgentNotifications: true });
  expect(rows).toHaveLength(1);
  expect(rows[0]).toMatchObject({
    type: 'message',
    value: { id: 'child-summary', content: 'Visible child result' },
  });
});

test('only suppresses successfully projected task calls and hides empty cleared lists', () => {
  const value = snapshot();
  const createdAt = '2026-09-04T00:00:01.000Z';
  const activity = (id: string, extra: Record<string, unknown>) =>
    ChatActivitySchema.parse({
      id,
      threadId,
      turnId,
      kind: 'tool',
      eventType: 'item.completed',
      status: 'done',
      title: 'TaskCreate',
      payload: {},
      createdAt,
      updatedAt: createdAt,
      ...extra,
    });
  value.activities = [
    activity('success', { toolCallId: 'call-1' }),
    activity('failure', { toolCallId: 'call-2', status: 'failed' }),
    activity('unknown', { toolCallId: 'call-3' }),
    activity('list', {
      kind: 'plan',
      eventType: 'claude.todo.updated',
      steps: [],
      payload: { sourceToolCallIds: ['call-1', 'call-2'] },
    }),
  ];
  const rows = buildChatTimeline(value);
  const ids = rows.flatMap((row) =>
    row.type === 'tool-group'
      ? row.values.map((activity) => activity.id)
      : row.type === 'activity'
        ? [row.value.id]
        : [],
  );
  expect(ids.sort()).toEqual(['failure', 'unknown']);
});

describe('Turn progress layout', () => {
  function progressSnapshot(running = false) {
    const value = snapshot(running ? 'running' : 'idle');
    const at = value.thread.createdAt;
    value.messages = ['user', 'assistant', 'user'].map((role, index) =>
      ChatMessageSchema.parse({
        id: `details-message-${index}`,
        threadId,
        turnId: index === 2 ? 'next-turn' : turnId,
        role,
        content: 'Response',
        status: 'done',
        ordinal: index * 3,
        createdAt: at,
        updatedAt: at,
      }),
    );
    value.activities = [
      ChatActivitySchema.parse({
        id: 'details-tasks',
        threadId,
        turnId,
        ordinal: 1,
        kind: 'plan',
        eventType: 'codex.plan.updated',
        title: 'Tasks',
        status: running ? 'running' : 'done',
        steps: [{ id: '1', title: 'Inspect', status: 'completed' }],
        payload: {},
        createdAt: at,
        updatedAt: at,
      }),
      ChatActivitySchema.parse({
        id: 'details-agents',
        threadId,
        turnId,
        ordinal: 4,
        kind: 'status',
        eventType: 'chat.agent.summary',
        title: 'Agents',
        status: 'done',
        payload: { executions: [] },
        createdAt: at,
        updatedAt: at,
      }),
    ];
    return value;
  }

  test('groups tasks and agents after the answer and before the next user with one changes owner', () => {
    const value = progressSnapshot();
    const rows = buildChatTimeline(value, { turnProgress: true, dockActiveTasks: true });
    const index = rows.findIndex((row) => row.type === 'turn-progress');
    expect(index).toBeGreaterThan(rows.findIndex((row) => row.id === 'message:details-message-1'));
    expect(index).toBeLessThan(rows.findIndex((row) => row.id === 'message:details-message-2'));
    expect(rows[index]).toMatchObject({
      tasks: [value.activities[0]],
      agents: [value.activities[1]],
    });
    expect(rows.filter((row) => row.type === 'turn-progress')).toHaveLength(1);
    expect(turnHasProgress(rows, turnId)).toBe(true);
    expect(rows.some((row) => row.id === 'activity:details-tasks')).toBe(false);
    expect(activeChatTaskPlans(value)).toEqual([]);
  });

  test('docks live tasks once and retains them through logical-turn continuation', () => {
    const value = progressSnapshot(true);
    value.thread.activeTurnId = TurnIdSchema.parse('continuation');
    value.thread.agentTurn = { logicalTurnId: turnId, phase: 'waiting-agents' };
    expect(activeChatTaskPlans(value)).toEqual([value.activities[0]!]);
    const rows = buildChatTimeline(value, { turnProgress: true, dockActiveTasks: true });
    expect(rows.some((row) => row.id === 'activity:details-tasks')).toBe(false);
    expect(rows.some((row) => row.type === 'turn-progress')).toBe(false);
    expect(
      buildChatTimeline(value, { turnProgress: true }).some(
        (row) => row.id === 'activity:details-tasks',
      ),
    ).toBe(true);
  });

  test('retains orphaned task history before the next user and supports task-only turns', () => {
    const value = progressSnapshot();
    value.messages = value.messages.slice(2);
    value.activities = value.activities.slice(0, 1);
    const rows = buildChatTimeline(value, { turnProgress: true });
    expect(rows[0]?.type).toBe('turn-progress');
    expect(rows[1]?.id).toBe('message:details-message-2');
  });

  test('settles details when logical agent work ends without changing provider messages', () => {
    const value = progressSnapshot();
    value.thread.agentTurn = { logicalTurnId: turnId, phase: 'waiting-agents' };
    const project = createChatTimelineProjector();
    const options = { turnProgress: true, dockActiveTasks: true };
    expect(project(value, options).some((row) => row.type === 'turn-progress')).toBe(false);
    const settled = { ...value, thread: { ...value.thread, agentTurn: null } };
    expect(project(settled, options).some((row) => row.type === 'turn-progress')).toBe(true);
  });

  test('reconciles unchanged details and updates changed task states', () => {
    const value = progressSnapshot();
    const before = buildChatTimeline(value, { turnProgress: true });
    const same = reconcileChatTimeline(before, buildChatTimeline(value, { turnProgress: true }));
    expect(same).toBe(before);
    value.activities[0] = {
      ...value.activities[0]!,
      steps: [{ id: '1', title: 'Inspect', status: 'pending' }],
    };
    const after = reconcileChatTimeline(before, buildChatTimeline(value, { turnProgress: true }));
    expect(after.find((row) => row.type === 'turn-progress')).not.toBe(
      before.find((row) => row.type === 'turn-progress'),
    );
  });
});
