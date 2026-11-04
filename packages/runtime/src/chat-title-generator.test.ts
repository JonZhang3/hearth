import { expect, test } from 'bun:test';

import { ChatTitleGenerator, titleTextCommand } from './chat-title-generator.ts';
import { ProviderSessionSchema, ModelSelectionSchema } from '@hearth/contracts';

const selection = ModelSelectionSchema.parse({ instanceId: 'codex', model: 'chat-model' });
const session = ProviderSessionSchema.parse({
  threadId: 'chat',
  providerInstanceId: 'codex',
  provider: 'codex',
  providerAccountId: 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa',
  modelSelection: selection,
  cwd: '/workspace',
  runtimeMode: 'provider-default',
  status: 'ready',
  createdAt: new Date(0).toISOString(),
  updatedAt: new Date(0).toISOString(),
});

test('unavailable explicit title selection never falls back to another model', async () => {
  const generator = new ChatTitleGenerator(
    {
      getApplicationSettings: () => ({ chatTitleModel: selection }),
      resolveChatTitleSelection: () => null,
      get: () => {
        throw new Error('must not launch');
      },
    } as never,
    {} as never,
  );
  expect(
    await generator.generate(session, 'Request', new AbortController().signal),
  ).toBeUndefined();
});

test('Claude title launch disables tools and history while preserving selected effort', () => {
  const command = titleTextCommand(
    {
      kind: 'claude',
      displayName: 'Claude',
      executable: 'claude',
      environment: {},
      selection: { ...selection, options: { reasoningEffort: 'low' } },
    },
    '/isolated',
  );
  expect(command[command.indexOf('--tools') + 1]).toBe('');
  expect(command).toContain('--no-session-persistence');
  expect(command).toContain('--strict-mcp-config');
  expect(command[command.indexOf('--setting-sources') + 1]).toBe('user');
  expect(JSON.parse(command[command.indexOf('--settings') + 1]!)).toMatchObject({
    disableAllHooks: true,
  });
  expect(command[command.indexOf('--effort') + 1]).toBe('low');
});
