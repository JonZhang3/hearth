import { describe, expect, test } from 'bun:test';
import type { ChatTab, WorkspaceId, WorkspaceSession } from '@hearth/contracts';

import {
  CHAT_BACKGROUND_TAB_RETAIN_LIMIT,
  CHAT_RETAIN_TTL_MS,
  chatViewKey,
  projectRetainedChatViews,
  selectChatEvictions,
  type ChatRetentionClock,
  type RetainedChatView,
} from '../src/renderer/features/chat/chat-view-retention';

const workspaceId = (value: string) => value as WorkspaceId;
const chatTab = (workspace: WorkspaceId, id: string): ChatTab =>
  ({
    kind: 'chat',
    status: 'ready',
    id,
    threadId: `thread-${id}`,
    workspaceId: workspace,
  }) as ChatTab;
const session = (workspace: WorkspaceId, tabs: ChatTab[]): WorkspaceSession =>
  ({ workspaceId: workspace, tabs }) as WorkspaceSession;
const view = (workspace: WorkspaceId, id: string): RetainedChatView => {
  const tab = chatTab(workspace, id);
  return { key: chatViewKey(workspace, id), tab, workspaceId: workspace };
};

describe('Retained Chat layer', () => {
  test('keeps a Chat mounted while projecting the newly visible Workspace Chat', () => {
    const firstWorkspace = workspaceId('workspace-a');
    const secondWorkspace = workspaceId('workspace-b');
    const first = chatTab(firstWorkspace, 'chat-a');
    const second = chatTab(secondWorkspace, 'chat-b');
    const valid = new Set([firstWorkspace, secondWorkspace]);
    const retained = projectRetainedChatViews(new Map(), valid, session(firstWorkspace, [first]), [
      first.id,
    ]);
    const switched = projectRetainedChatViews(retained, valid, session(secondWorkspace, [second]), [
      second.id,
    ]);

    expect([...switched.keys()]).toEqual([
      chatViewKey(firstWorkspace, first.id),
      chatViewKey(secondWorkspace, second.id),
    ]);
    expect(switched.get(chatViewKey(firstWorkspace, first.id))?.tab).toBe(first);
  });

  test('removes closed Chats and Chats owned by deleted Workspaces', () => {
    const firstWorkspace = workspaceId('workspace-a');
    const removedWorkspace = workspaceId('workspace-removed');
    const closed = view(firstWorkspace, 'chat-closed');
    const removed = view(removedWorkspace, 'chat-removed');
    const retained = new Map([
      [closed.key, closed],
      [removed.key, removed],
    ]);

    const projected = projectRetainedChatViews(
      retained,
      new Set([firstWorkspace]),
      session(firstWorkspace, []),
      [],
    );

    expect(projected.size).toBe(0);
  });

  test('evicts expired, over-budget Workspace, and over-budget background Chats', () => {
    const activeWorkspace = workspaceId('workspace-active');
    const nowMs = CHAT_RETAIN_TTL_MS * 2;
    const active = view(activeWorkspace, 'chat-active');
    const background = Array.from({ length: CHAT_BACKGROUND_TAB_RETAIN_LIMIT + 1 }, (_, index) =>
      view(workspaceId('workspace-recent'), `chat-${index}`),
    );
    const oldWorkspace = view(workspaceId('workspace-old'), 'chat-old-workspace');
    const expired = view(workspaceId('workspace-expired'), 'chat-expired');
    const fourthBackgroundWorkspace = view(workspaceId('workspace-fourth'), 'chat-fourth');
    const fifthBackgroundWorkspace = view(workspaceId('workspace-fifth'), 'chat-fifth');
    const clocks = new Map<string, ChatRetentionClock>();
    background.forEach((candidate, index) =>
      clocks.set(candidate.key, { hiddenSinceMs: nowMs - 1_000, sequence: 100 + index }),
    );
    clocks.set(oldWorkspace.key, { hiddenSinceMs: nowMs - 1_000, sequence: 2 });
    clocks.set(expired.key, { hiddenSinceMs: nowMs - CHAT_RETAIN_TTL_MS, sequence: 200 });
    clocks.set(fourthBackgroundWorkspace.key, { hiddenSinceMs: nowMs - 1_000, sequence: 1 });
    clocks.set(fifthBackgroundWorkspace.key, { hiddenSinceMs: nowMs - 1_000, sequence: 3 });

    const evicted = selectChatEvictions({
      activeWorkspaceId: activeWorkspace,
      clocks,
      nowMs,
      views: [
        active,
        ...background,
        oldWorkspace,
        expired,
        fourthBackgroundWorkspace,
        fifthBackgroundWorkspace,
      ],
    });

    expect(evicted.has(active.key)).toBeFalse();
    expect(evicted.has(expired.key)).toBeTrue();
    expect(evicted.has(fourthBackgroundWorkspace.key)).toBeTrue();
    expect(evicted.has(background[0]!.key)).toBeTrue();
  });
});
