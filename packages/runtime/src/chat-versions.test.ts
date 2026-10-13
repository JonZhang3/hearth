import { expect, test } from 'bun:test';
import { ChatMessageSchema, ChatThreadSchema, ThreadIdSchema } from '@hearth/contracts';
import { chatVersions, resolveChatVersion } from './chat-versions';
const root = ThreadIdSchema.parse('root');
const date = '2026-10-12T00:00:00.000Z';
const thread = (id: string, path: Record<string, string>, selectedAt = date) =>
  ChatThreadSchema.parse({
    id,
    workspaceId: 'workspace',
    title: 'Chat',
    providerInstanceId: null,
    modelId: null,
    runtimeMode: 'provider-default',
    interactionMode: 'default',
    messageCount: 1,
    configurationLocked: true,
    status: 'idle',
    activeTurnId: null,
    draft: '',
    createdAt: date,
    updatedAt: date,
    branch: { rootThreadId: root, path, active: true, selectedAt },
  });
const message = (id: string, key: string) =>
  ChatMessageSchema.parse({
    id,
    versionKey: key,
    threadId: root,
    role: 'user',
    content: 'Prompt',
    status: 'done',
    createdAt: date,
    updatedAt: date,
  });

test('nested versions retain independent ancestor and descendant choices', () => {
  const original = thread('root', { first: 'root' });
  const edited = thread('edited', { first: 'edited', second: 'edited' });
  const nested = thread(
    'nested',
    { first: 'edited', second: 'nested' },
    '2026-10-12T01:00:00.000Z',
  );
  const versions = chatVersions(
    nested,
    [message('copied-first', 'first'), message('copied-second', 'second')],
    [original, edited, nested],
  );
  expect(versions.map((version) => version.choices)).toEqual([
    [original.id, edited.id],
    [edited.id, nested.id],
  ]);
  expect(resolveChatVersion([original, edited, nested], root, 'first', edited.id)?.id).toBe(
    nested.id,
  );
  expect(resolveChatVersion([original, edited, nested], root, 'first', original.id)?.id).toBe(root);
});

test('separate forks and unrelated version families never enter the selector', () => {
  const original = thread('root', { first: 'root' });
  const fork = ChatThreadSchema.parse({
    ...thread('fork', { first: 'fork' }),
    branch: { rootThreadId: 'fork', path: { first: 'fork' }, active: true, selectedAt: date },
  });
  expect(chatVersions(original, [message('first', 'first')], [original, fork])).toEqual([]);
  expect(resolveChatVersion([original, fork], root, 'first', fork.id)).toBeUndefined();
});
