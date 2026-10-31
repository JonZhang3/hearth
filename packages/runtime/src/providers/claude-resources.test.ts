import { expect, test } from 'bun:test';
import { mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import {
  ProviderInstanceConfigSchema,
  ProviderInstanceIdSchema,
  ThreadIdSchema,
} from '@hearth/contracts';
import { InternalProcessRegistry } from '../internal-process-registry.ts';
import { ClaudeAdapter } from './claude.ts';

/** Exercises the real SDK protocol without model calls, credentials, or a Chat writer. */
function fixture(respond: boolean) {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-claude-resources-'));
  const script = join(directory, 'cli.mjs');
  const log = join(directory, 'requests.jsonl');
  writeFileSync(
    script,
    `
    import { appendFileSync } from 'node:fs';
    import { createInterface } from 'node:readline';
    const log = ${JSON.stringify(log)};
    appendFileSync(log, JSON.stringify({ cwd: process.cwd(), args: process.argv, sessionStateEvents: process.env.CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS, entrypoint: process.env.CLAUDE_CODE_ENTRYPOINT }) + '\\n');
    createInterface({ input: process.stdin }).on('line', line => {
      const message = JSON.parse(line);
      appendFileSync(log, JSON.stringify(message) + '\\n');
      if (${respond} && message.type === 'control_request') {
        process.stdout.write(JSON.stringify({
          type: 'control_response',
          response: { subtype: 'success', request_id: message.request_id, response: {
            commands: [
              { name: 'code-review', description: 'Review changes', argumentHint: '<file>', aliases: ['review'] },
              { name: 'simplify', description: 'Review code quality', argumentHint: '' },
            ], models: [],
          } },
        }) + '\\n');
      }
    });
  `,
  );
  const registry = new InternalProcessRegistry();
  const adapter = new ClaudeAdapter(
    ProviderInstanceConfigSchema.parse({
      instanceId: 'claude-resources',
      kind: 'claude',
      displayName: 'Claude',
      enabled: true,
      binaryPath: script,
    }),
    undefined,
    undefined,
    { HOME: directory, CLAUDE_CONFIG_DIR: directory },
    registry,
  );
  return { directory, log, registry, adapter };
}

async function expectClosed(registry: InternalProcessRegistry) {
  for (let attempt = 0; attempt < 100 && registry.list().length; attempt++)
    await new Promise((resolve) => setTimeout(resolve, 10));
  expect(registry.list()).toEqual([]);
}

test('discovers Claude Skills with argument hints without a resident session or a user prompt', async () => {
  const { directory, log, registry, adapter } = fixture(true);
  try {
    const threadId = ThreadIdSchema.parse('unloaded-thread');
    expect(adapter.hasSession(threadId)).toBeFalse();
    expect(await adapter.discoverResources(directory, AbortSignal.timeout(5000))).toEqual([
      {
        kind: 'skill',
        name: 'code-review',
        description: 'Review changes',
        execution: 'native',
        invocation: 'code-review',
        argumentHint: '<file>',
        aliases: ['review'],
      },
      {
        kind: 'skill',
        name: 'simplify',
        description: 'Review code quality',
        execution: 'native',
        invocation: 'simplify',
      },
    ]);
    expect(adapter.hasSession(threadId)).toBeFalse();
    await expectClosed(registry);
    const records = readFileSync(log, 'utf8')
      .trim()
      .split('\n')
      .map((line) => JSON.parse(line));
    expect(realpathSync(records[0].cwd)).toBe(realpathSync(directory));
    expect(records[0].args).toContain('--no-session-persistence');
    expect(records[0].entrypoint).toBe('sdk-ts');
    expect(records.slice(1).some((record) => record.type === 'user')).toBeFalse();
  } finally {
    await adapter.dispose();
    rmSync(directory, { recursive: true, force: true });
  }
}, 10000);

test('cancels a stalled Claude command query and releases the discovery child', async () => {
  const { directory, registry, adapter } = fixture(false);
  try {
    await expect(adapter.discoverResources(directory, AbortSignal.timeout(500))).rejects.toThrow();
    await expectClosed(registry);
    await expect(adapter.discoverResources(directory, AbortSignal.abort())).rejects.toThrow();
    expect(registry.list()).toEqual([]);
  } finally {
    await adapter.dispose();
    rmSync(directory, { recursive: true, force: true });
  }
}, 10000);

test('Claude Chat preserves its identity and lifecycle options across SDK recovery', async () => {
  const { directory, log, registry, adapter } = fixture(true);
  try {
    const session = await adapter.startSession({
      threadId: ThreadIdSchema.parse('lifecycle-thread'),
      providerInstanceId: ProviderInstanceIdSchema.parse('claude-resources'),
      cwd: directory,
      runtimeMode: 'claude-default',
    });
    await (adapter as any).sessions.get('lifecycle-thread').queryRuntime.initializationResult();
    expect(await adapter.commands(ThreadIdSchema.parse('lifecycle-thread'))).toMatchObject([
      { kind: 'skill', name: 'code-review', argumentHint: '<file>', aliases: ['review'] },
      { kind: 'skill', name: 'simplify' },
    ]);
    const context = (adapter as any).sessions.get('lifecycle-thread');
    await (adapter as any).handleMessage(context, {
      type: 'system',
      subtype: 'commands_changed',
      commands: [{ name: 'new-skill', description: 'Live Skill', argumentHint: '<file>' }],
    });
    expect(await adapter.commands(ThreadIdSchema.parse('lifecycle-thread'))).toEqual([
      {
        kind: 'skill',
        name: 'new-skill',
        description: 'Live Skill',
        execution: 'native',
        invocation: 'new-skill',
        argumentHint: '<file>',
      },
    ]);
    await (adapter as any).handleMessage(context, {
      type: 'system',
      subtype: 'commands_changed',
      commands: [],
    });
    expect(await adapter.commands(ThreadIdSchema.parse('lifecycle-thread'))).toEqual([]);
    const records = readFileSync(log, 'utf8')
      .trim()
      .split('\n')
      .map((line) => JSON.parse(line));
    expect(records[0].sessionStateEvents).toBe('1');
    expect(records[0].entrypoint).toBe('hearth');

    await adapter.stopSession(session.threadId);
    await adapter.recoverSession({ session });
    await (adapter as any).sessions.get(session.threadId).queryRuntime.initializationResult();
    const recovered = readFileSync(log, 'utf8')
      .trim()
      .split('\n')
      .map((line) => JSON.parse(line))
      .filter((record) => record.args);
    expect(recovered).toHaveLength(2);
    expect(recovered[1].entrypoint).toBe('hearth');
    expect(
      recovered[1].args.some((argument: string) => argument.startsWith('--resume=')),
    ).toBeTrue();
  } finally {
    await adapter.dispose();
    await expectClosed(registry);
    rmSync(directory, { recursive: true, force: true });
  }
}, 10000);
