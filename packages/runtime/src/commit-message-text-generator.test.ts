import { afterEach, describe, expect, test } from 'bun:test';
import { chmodSync, existsSync, readFileSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { ProviderInstanceIdSchema } from '@hearth/contracts';

import {
  buildCommitMessageCommand,
  CommitMessageTextGenerator,
} from './commit-message-text-generator.ts';
import type { CommitMessageProviderLaunch } from './provider-registry.ts';

const directories: string[] = [];

afterEach(() => {
  for (const directory of directories.splice(0))
    rmSync(directory, { recursive: true, force: true });
});

function launch(
  kind: CommitMessageProviderLaunch['kind'],
  options: Record<string, string | boolean> = {},
): CommitMessageProviderLaunch {
  return {
    kind,
    displayName: kind,
    executable: kind,
    environment: { ...process.env } as Record<string, string>,
    selection: { instanceId: ProviderInstanceIdSchema.parse(kind), model: 'model-id', options },
  };
}

describe('commit-message Provider commands', () => {
  test('builds fixed one-shot commands for every supported Provider', () => {
    expect(
      buildCommitMessageCommand(launch('codex', { reasoningEffort: 'high' }), '/workspace'),
    ).toEqual([
      'exec',
      '--ephemeral',
      '--skip-git-repo-check',
      '-s',
      'read-only',
      '--model',
      'model-id',
      '-c',
      'model_reasoning_effort=high',
    ]);
    expect(
      buildCommitMessageCommand(launch('claude', { reasoningEffort: 'low' }), '/workspace'),
    ).toEqual([
      '-p',
      '--output-format',
      'text',
      '--model',
      'model-id',
      '--permission-mode',
      'plan',
      '--effort',
      'low',
    ]);
    expect(
      buildCommitMessageCommand(launch('opencode', { variant: 'high' }), '/workspace'),
    ).toEqual([
      'run',
      '--model',
      'model-id',
      '--agent',
      'plan',
      '--format',
      'default',
      '--variant',
      'high',
    ]);
    expect(
      buildCommitMessageCommand(launch('pi', { reasoningEffort: 'medium' }), '/workspace'),
    ).toEqual([
      '--print',
      '--no-session',
      '--no-tools',
      '--no-extensions',
      '--no-skills',
      '--no-context-files',
      '--mode',
      'text',
      '--model',
      'model-id',
      '--thinking',
      'medium',
    ]);
  });

  test('attaches OpenCode generation to the configured server and workspace', () => {
    expect(
      buildCommitMessageCommand(
        { ...launch('opencode'), serverUrl: 'http://127.0.0.1:4096/' },
        '/workspace',
      ),
    ).toEqual([
      'run',
      '--model',
      'model-id',
      '--agent',
      'plan',
      '--format',
      'default',
      '--attach',
      'http://127.0.0.1:4096/',
      '--dir',
      '/workspace',
    ]);
  });

  test('pipes the prompt to a standalone process and returns stdout', async () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-commit-message-process-'));
    directories.push(directory);
    const executable = join(directory, 'agent');
    writeFileSync(
      executable,
      '#!/usr/bin/env node\nlet input = ""; process.stdin.on("data", c => input += c); process.stdin.on("end", () => process.stdout.write(input));\n',
    );
    chmodSync(executable, 0o755);
    const generator = new CommitMessageTextGenerator();
    const output = await generator.generate(
      { ...launch('pi'), executable },
      directory,
      'prompt from stdin',
      new AbortController().signal,
    );
    expect(output).toBe('prompt from stdin');
    await generator.close();
  });

  test('preserves UTF-8 characters split across stdout chunks', async () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-commit-message-utf8-'));
    directories.push(directory);
    const executable = join(directory, 'agent');
    writeFileSync(
      executable,
      `#!/usr/bin/env node
const bytes = Buffer.from('修复 🐛');
for (let index = 0; index < bytes.length; index += 1) {
  setTimeout(() => process.stdout.write(bytes.subarray(index, index + 1)), index * 5);
}
setTimeout(() => process.exit(0), bytes.length * 5 + 20);
`,
    );
    chmodSync(executable, 0o755);
    const generator = new CommitMessageTextGenerator();
    const output = await generator.generate(
      { ...launch('pi'), executable },
      directory,
      'prompt',
      new AbortController().signal,
    );
    expect(output).toBe('修复 🐛');
    await generator.close();
  });

  test('cancels a running standalone process', async () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-commit-message-cancel-'));
    directories.push(directory);
    const executable = join(directory, 'agent');
    writeFileSync(
      executable,
      '#!/usr/bin/env node\nprocess.stdin.resume(); setInterval(() => {}, 1000);\n',
    );
    chmodSync(executable, 0o755);
    const generator = new CommitMessageTextGenerator();
    const controller = new AbortController();
    const generation = generator.generate(
      { ...launch('pi'), executable },
      directory,
      'prompt',
      controller.signal,
    );
    controller.abort();
    await expect(generation).rejects.toMatchObject({ code: 'TEXT_GENERATION_CANCELLED' });
    await generator.close();
  });
});

test('restricted auxiliary cancellation waits for the process to exit before returning', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-title-cancel-'));
  directories.push(directory);
  const pidPath = join(directory, 'pid');
  const executable = join(directory, 'agent');
  writeFileSync(
    executable,
    '#!/usr/bin/env node\nrequire("fs").writeFileSync("pid", String(process.pid)); setInterval(() => {}, 1000);\n',
  );
  chmodSync(executable, 0o755);
  const generator = new CommitMessageTextGenerator();
  const controller = new AbortController();
  const task = generator.generate(
    { ...launch('pi'), executable },
    directory,
    '',
    controller.signal,
    [],
  );
  try {
    const deadline = Date.now() + 2_000;
    while (!existsSync(pidPath) && Date.now() < deadline)
      await new Promise((resolve) => setTimeout(resolve, 10));
    expect(existsSync(pidPath)).toBe(true);
    const pid = Number(readFileSync(pidPath, 'utf8'));
    controller.abort();
    await expect(task).rejects.toMatchObject({ code: 'TEXT_GENERATION_CANCELLED' });
    expect(() => process.kill(pid, 0)).toThrow();
  } finally {
    controller.abort();
    await generator.close();
  }
});
