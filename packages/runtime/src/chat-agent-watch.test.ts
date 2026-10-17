import { expect, test } from 'bun:test';
import {
  ChatAgentDescriptorSchema,
  ChatMessageSchema,
  ChatThreadSchema,
  type ChatAgentDescriptor,
  type ChatMessage,
} from '@hearth/contracts';
import { ChatManager } from './chat-manager';
import { RuntimeEventBus } from './event-bus';

const at = '2026-10-17T00:00:00.000Z';
function fixture() {
  const parent = ChatThreadSchema.parse({
    id: 'parent',
    workspaceId: 'workspace',
    title: 'Parent',
    providerInstanceId: null,
    modelId: null,
    runtimeMode: 'provider-default',
    interactionMode: 'default',
    status: 'idle',
    messageCount: 0,
    configurationLocked: false,
    activeTurnId: null,
    draft: '',
    createdAt: at,
    updatedAt: at,
  });
  const agent = ChatAgentDescriptorSchema.parse({
    id: 'child',
    kind: 'provider',
    parentThreadId: parent.id,
    workspaceId: parent.workspaceId,
    parentAgentId: null,
    threadId: null,
    providerInstanceId: null,
    providerKind: 'pi',
    modelId: null,
    title: 'Child',
    detailMode: 'provider-timeline',
    status: 'running',
    createdAt: at,
    updatedAt: at,
  });
  const sibling = { ...agent, id: 'sibling' };
  let sequence = 1;
  let listener: ((agent: ChatAgentDescriptor, item?: ChatMessage) => void) | undefined;
  let reads = 0;
  const storage: any = {
    getChatThread: () => parent,
    listChatChildThreads: () => [],
    listChatProviderAgents: () => [agent, sibling],
    getChatThreadSequence: () => sequence,
    getWorkspace: () => ({ path: '/tmp/child' }),
    getChatProviderAgentSnapshot: (_: string, id: string) => {
      reads++;
      return {
        agent: id === agent.id ? agent : sibling,
        snapshotSequence: sequence,
        messages: [],
        activities: [],
      };
    },
    onAgentProjection: (callback: typeof listener) => {
      listener = callback;
      return () => {
        listener = undefined;
      };
    },
  };
  const bus = new RuntimeEventBus('test' as never);
  const updates: any[] = [];
  bus.on(({ event }) => {
    if (event.type === 'chat.agent.updated') updates.push(event);
  });
  const manager = new ChatManager(storage, { list: () => [] } as never, bus);
  return {
    manager,
    agent,
    sibling,
    updates,
    reads: () => reads,
    write: (owner: ChatAgentDescriptor, message?: ChatMessage) => {
      sequence++;
      listener?.(owner, message);
    },
    close: () => {
      (manager as any).unsubscribe();
      (manager as any).unsubscribeAgentProjection?.();
      bus.close();
    },
  };
}

test('child watches deliver item deltas independently of sibling revisions', () => {
  const f = fixture();
  try {
    const input = {
      parentThreadId: f.agent.parentThreadId,
      agentId: f.agent.id,
      subscriptionId: 'one',
    };
    f.manager.watchAgent(input);
    const reads = f.reads();
    f.write(f.sibling);
    expect(f.updates).toHaveLength(0);
    const message = ChatMessageSchema.parse({
      id: 'message',
      threadId: f.agent.parentThreadId,
      ordinal: 0,
      role: 'assistant',
      content: 'Delta',
      status: 'streaming',
      createdAt: at,
      updatedAt: at,
    });
    f.write(f.agent, message);
    expect(f.updates).toHaveLength(1);
    expect(f.updates[0]).toMatchObject({
      baseSequence: 1,
      sequence: 3,
      subscriptionId: 'one',
      messages: [message],
    });
    expect(f.reads()).toBe(reads);
    f.manager.unwatchAgent(input);
    f.write(f.agent, message);
    expect(f.updates).toHaveLength(1);
  } finally {
    f.close();
  }
});

test('snapshot after watch includes racing writes and expired watches do not deliver', () => {
  const f = fixture();
  try {
    const input = {
      parentThreadId: f.agent.parentThreadId,
      agentId: f.agent.id,
      subscriptionId: 'one',
    };
    f.manager.watchAgent(input);
    f.write(f.agent);
    const snapshot = f.manager.readAgent(input.parentThreadId, input.agentId);
    expect(snapshot.snapshotSequence).toBe(f.updates[0].sequence);
    expect(snapshot.workspacePath).toBe('/tmp/child');
    expect(() => f.manager.watchAgent({ ...input, agentId: f.sibling.id })).toThrow();
    (f.manager as any).agentWatches.get('one').expiresAt = 0;
    f.write(f.agent);
    expect(f.updates).toHaveLength(1);
  } finally {
    f.close();
  }
});

test('managed details page the child workspace and retain direct-child and parent navigation', () => {
  const f = fixture();
  const manager = f.manager as any;
  const parent = manager.storage.getChatThread();
  const child = ChatThreadSchema.parse({
    ...parent,
    id: 'managed',
    parentThreadId: parent.id,
    workspaceId: 'other-workspace',
    title: 'Managed',
  });
  const grandchild = ChatThreadSchema.parse({
    ...child,
    id: 'grandchild',
    parentThreadId: child.id,
  });
  const native = ChatAgentDescriptorSchema.parse({
    ...f.agent,
    id: 'native',
    parentThreadId: child.id,
    workspaceId: child.workspaceId,
  });
  const reads: unknown[] = [];
  Object.assign(manager.storage, {
    listPendingChatActivities: () => [],
    getChatThread: (id: string) => [parent, child, grandchild].find((thread) => thread.id === id),
    listChatChildThreads: (id: string) =>
      [child, grandchild].filter((thread) => thread.parentThreadId === id),
    listChatProviderAgents: (id: string) => (id === child.id ? [native] : []),
    getWorkspace: (id: string) => ({
      path: id === child.workspaceId ? '/tmp/other' : '/tmp/parent',
    }),
    getChatAgentPage: (...args: unknown[]) => {
      reads.push(args);
      return {
        messages: [],
        activities: [],
        page: { startCursor: null, endCursor: null, hasOlder: false, hasNewer: false },
      };
    },
    getChatProviderAgentSnapshot: () => ({
      agent: native,
      snapshotSequence: 1,
      messages: [],
      activities: [],
    }),
  });
  try {
    const detail = f.manager.readAgent(parent.id, child.id, { limit: 25 });
    expect(detail.workspacePath).toBe('/tmp/other');
    expect(reads).toEqual([[child.id, undefined, { limit: 25 }]]);
    expect(detail.children?.map((value) => value.id)).toEqual(['grandchild', 'native']);
    expect(f.manager.readAgent(parent.id, grandchild.id).parentAgent?.id).toBe(child.id);
    expect(f.manager.readAgent(child.id, native.id).parentAgent?.id).toBe(child.id);
    f.manager.watchAgent({
      parentThreadId: parent.id,
      agentId: child.id,
      subscriptionId: 'managed-watch',
    });
    const pageReads = reads.length;
    const message = ChatMessageSchema.parse({
      id: 'managed-message',
      threadId: child.id,
      ordinal: 1,
      role: 'assistant',
      content: 'Streaming child text',
      status: 'streaming',
      createdAt: at,
      updatedAt: at,
    });
    manager.storage.getChatMessage = () => message;
    manager.storage.getChatThreadSequence = () => 2;
    manager.events.publish({
      type: 'chat.updated',
      eventId: 'managed-event',
      threadId: child.id,
      workspaceId: child.workspaceId,
      createdAt: at,
      sequence: 2,
      thread: child,
      messageAppends: [
        { messageId: message.id, contentLength: 0, text: message.content, updatedAt: at },
      ],
    });
    expect(reads.length).toBe(pageReads);
    expect(f.updates.at(-1)).toMatchObject({
      subscriptionId: 'managed-watch',
      messages: [message],
      invalidate: false,
    });
  } finally {
    f.close();
  }
});
