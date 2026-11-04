import type { CommitMessageProviderLaunch } from './provider-registry.ts';
import { afterEach, expect, test } from 'bun:test';
import { chmodSync, existsSync, readFileSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { ProviderInstanceIdSchema } from '@hearth/contracts';

import { CommitMessageTextGenerator } from './commit-message-text-generator.ts';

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
