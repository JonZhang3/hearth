import { describe, expect, test } from 'bun:test';
import { once } from 'node:events';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { ProviderInstanceConfigSchema, ThreadIdSchema } from '@hearth/contracts';
import { InternalProcessRegistry } from '../internal-process-registry.ts';
import { createTrackedClaudeProcess } from './claude-process.ts';
import { ClaudeAdapter } from './claude.ts';

const timeout = (ms: number) => AbortSignal.timeout(ms);

describe('Claude process diagnostics', () => {
  test('retains a bounded UTF-8 stderr tail and the original error cause', async () => {
    const observer = createTrackedClaudeProcess(new InternalProcessRegistry(), {});
    const child = observer.spawn({
      command: process.execPath,
      args: ['-e', "process.stderr.write('x'.repeat(9000) + '配置错误'); process.exitCode = 1;"],
      env: process.env,
      signal: timeout(5000),
    });
    await once(child, 'exit');
    const original = new Error('Claude Code process exited with code 1');
    const enriched = await observer.withDiagnostics(original);
    expect(enriched.cause).toBe(original);
    expect(enriched.message).toEndWith('配置错误');
    expect(enriched.message.split('. stderr: ')[1]).toHaveLength(8192);
    expect(await observer.withDiagnostics(enriched)).toBe(enriched);
  });

  test('preserves the original error when no diagnostics exist', async () => {
    const observer = createTrackedClaudeProcess(new InternalProcessRegistry(), {});
    const original = new Error('spawn failed');
    expect(await observer.withDiagnostics(original)).toBe(original);
  });

  test('does not wait indefinitely or terminate a child that keeps stderr open', async () => {
    const observer = createTrackedClaudeProcess(new InternalProcessRegistry(), {});
    const child = observer.spawn({
      command: process.execPath,
      args: ['-e', "process.stderr.write('transport failed'); setInterval(() => {}, 1000);"],
      env: process.env,
      signal: timeout(5000),
    });
    try {
      await once(child.stderr, 'data');
      const started = performance.now();
      const error = await observer.withDiagnostics(new Error('Transport error'));
      expect(error.message).toContain('transport failed');
      expect(performance.now() - started).toBeLessThan(1500);
      expect(child.exitCode).toBeNull();
    } finally {
      const exited = once(child, 'exit');
      child.kill();
      await exited;
    }
  });

  test.each([undefined, 'sdk-ts', 'sdk-cli', 'custom-client', ''])(
    'sets Chat identity and native task tools in the SDK child with entrypoint %s',
    async (entrypoint) => {
      const directory = mkdtempSync(join(tmpdir(), 'hearth-claude-task-tools-'));
      const script = join(directory, 'cli.mjs');
      const capture = join(directory, 'task-env.json');
      writeFileSync(
        script,
        `import { writeFileSync } from 'node:fs';
writeFileSync(${JSON.stringify(capture)}, JSON.stringify({
  enabled: process.env.CLAUDE_CODE_ENABLE_TODO_TOOLS,
  legacy: process.env.CLAUDE_CODE_ENABLE_TASKS,
  entrypoint: process.env.CLAUDE_CODE_ENTRYPOINT,
}));
process.exitCode = 1;
`,
      );
      const adapter = new ClaudeAdapter(
        ProviderInstanceConfigSchema.parse({
          instanceId: 'claude-task-tools',
          kind: 'claude',
          displayName: 'Claude',
          enabled: true,
          binaryPath: script,
        }),
        undefined,
        undefined,
        {
          HOME: directory,
          CLAUDE_CONFIG_DIR: directory,
          CLAUDE_CODE_ENABLE_TASKS: '0',
          CLAUDE_CODE_ENTRYPOINT: entrypoint,
        },
      );
      try {
        await adapter.startSession({
          threadId: ThreadIdSchema.parse('task-tools-thread'),
          providerInstanceId: adapter.config.instanceId,
          cwd: directory,
          runtimeMode: 'claude-default',
        });
        for await (const event of adapter.events) {
          if (event.type === 'runtime.error') break;
        }
        expect(JSON.parse(readFileSync(capture, 'utf8'))).toEqual({
          enabled: '1',
          legacy: '0',
          entrypoint: 'hearth',
        });
      } finally {
        await adapter.dispose();
        rmSync(directory, { recursive: true, force: true });
      }
    },
    15000,
  );

  test('propagates actual SDK startup stderr through model discovery and Chat errors', async () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-claude-diagnostics-'));
    const script = join(directory, 'cli.mjs');
    writeFileSync(
      script,
      "process.stderr.write('CLI initialization refused: invalid configuration\\n'); process.exitCode = 1;\n",
    );
    const adapter = new ClaudeAdapter(
      ProviderInstanceConfigSchema.parse({
        instanceId: 'claude-diagnostics',
        kind: 'claude',
        displayName: 'Claude',
        enabled: true,
        binaryPath: script,
      }),
      undefined,
      undefined,
      { HOME: directory, CLAUDE_CONFIG_DIR: directory },
      new InternalProcessRegistry(),
    );
    try {
      await expect((adapter as any).discoverModels(timeout(5000))).rejects.toThrow(
        'CLI initialization refused: invalid configuration',
      );
      const threadId = ThreadIdSchema.parse('diagnostics-thread');
      await adapter.startSession({
        threadId,
        providerInstanceId: adapter.config.instanceId,
        cwd: directory,
        runtimeMode: 'claude-default',
      });
      const event = await (async () => {
        for await (const entry of adapter.events) {
          if (entry.type === 'runtime.error') return entry;
        }
        throw new Error('Missing runtime error');
      })();
      expect(event.payload).toMatchObject({
        message: expect.stringContaining('CLI initialization refused: invalid configuration'),
      });
    } finally {
      await adapter.dispose();
      rmSync(directory, { recursive: true, force: true });
    }
  }, 15000);
});
