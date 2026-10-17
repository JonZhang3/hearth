import { strict as assert } from 'node:assert';
import { test } from 'node:test';
import { mkdtempSync, realpathSync, mkdirSync, writeFileSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { randomUUID } from 'node:crypto';
import { claudeSessionTitle } from './claude-session-title.ts';

test('Claude SDK reads and renames only the selected account in an isolated worker', async () => {
  const root = realpathSync(mkdtempSync(join(tmpdir(), 'hearth-claude-title-')));
  const cwd = join(root, 'workspace');
  const id = randomUUID();
  const original = process.env.CLAUDE_CONFIG_DIR;
  const file = (account: string) =>
    join(root, account, 'projects', cwd.replace(/[^a-zA-Z0-9]/g, '-'), `${id}.jsonl`);
  try {
    mkdirSync(cwd);
    for (const account of ['a', 'b']) {
      const path = file(account);
      mkdirSync(join(path, '..'), { recursive: true });
      writeFileSync(
        path,
        [
          {
            type: 'user',
            sessionId: id,
            uuid: randomUUID(),
            cwd,
            timestamp: new Date().toISOString(),
            message: { role: 'user', content: 'First prompt' },
          },
          { type: 'ai-title', sessionId: id, aiTitle: `Generated ${account}` },
        ]
          .map((row) => JSON.stringify(row))
          .join('\n') + '\n',
      );
    }
    const env = { ...process.env, CLAUDE_CONFIG_DIR: join(root, 'a') };
    assert.equal(await claudeSessionTitle(env, id, cwd), 'Generated a');
    await claudeSessionTitle(env, id, cwd, 'Chosen name');
    assert.equal(await claudeSessionTitle(env, id, cwd), 'Chosen name');
    assert.ok(!readFileSync(file('b'), 'utf8').includes('Chosen name'));
    assert.equal(process.env.CLAUDE_CONFIG_DIR, original);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});
