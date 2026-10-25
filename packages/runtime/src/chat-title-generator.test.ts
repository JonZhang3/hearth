import { expect, test } from 'bun:test';
import { existsSync } from 'node:fs';
import {
  ChatTitleGenerator,
  chatTitlePrompt,
  normalizeChatTitle,
  titleTextCommand,
} from './chat-title-generator.ts';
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

test('title prompt bounds Unicode transcript data and rejects malformed responses', () => {
  const data = JSON.parse(chatTitlePrompt('😀'.repeat(5_000)).split('\n').at(-1)!);
  expect(Array.from(data.user)).toHaveLength(4_000);
  expect(data.assistant).toBeUndefined();
  expect(normalizeChatTitle('  修复登录  ')).toBe('修复登录');
  for (const value of ['', 'A\nB', 'x'.repeat(81), '{"title":"A"}', '```A```', 'a\u0000'])
    expect(normalizeChatTitle(value)).toBeUndefined();
});

test.each([false, true])(
  'title generation fixes account and model ownership (explicit: %s)',
  async (explicit) => {
    const chosen = explicit
      ? ModelSelectionSchema.parse({ instanceId: 'other', model: 'small' })
      : selection;
    const activeAccount = 'bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb';
    let directory = '';
    const lookups: unknown[] = [];
    const generator = new ChatTitleGenerator(
      {
        getApplicationSettings: () => ({ chatTitleModel: explicit ? chosen : null }),
        resolveChatTitleSelection: (fallback: unknown) => {
          expect(fallback).toEqual(selection);
          return chosen;
        },
        activeAccountId: () => activeAccount,
        get: (instance: string, account: string) => {
          lookups.push([instance, account]);
          return {
            generateTitle: async (input: any) => {
              expect(input.selection).toEqual(chosen);
              directory = input.cwd;
              expect(directory).not.toBe(session.cwd);
              expect(existsSync(directory)).toBe(true);
              return 'Generated title';
            },
          };
        },
      } as never,
      {} as never,
    );
    expect(await generator.generate(session, 'Request', new AbortController().signal)).toBe(
      'Generated title',
    );
    expect(lookups).toEqual([
      [chosen.instanceId, explicit ? activeAccount : session.providerAccountId],
    ]);
    expect(existsSync(directory)).toBe(false);
  },
);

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

test('cancellation cleans the auxiliary working directory', async () => {
  let directory = '';
  let started!: () => void;
  const ready = new Promise<void>((resolve) => {
    started = resolve;
  });
  const controller = new AbortController();
  const generator = new ChatTitleGenerator(
    {
      getApplicationSettings: () => ({ chatTitleModel: null }),
      resolveChatTitleSelection: () => selection,
      get: () => ({
        generateTitle: async (input: any) => {
          directory = input.cwd;
          started();
          await new Promise<void>((_resolve, reject) =>
            input.signal.addEventListener('abort', () => reject(new Error('cancelled')), {
              once: true,
            }),
          );
          return '';
        },
      }),
    } as never,
    {} as never,
  );
  const task = generator.generate(session, 'Request', controller.signal);
  await ready;
  controller.abort();
  await expect(task).rejects.toThrow('cancelled');
  expect(existsSync(directory)).toBe(false);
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
