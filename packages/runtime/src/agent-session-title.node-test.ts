import { strict as assert } from 'node:assert';
import { test } from 'node:test';
import { DatabaseSync } from 'node:sqlite';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { readAgentSessionChatTitle } from './agent-session-title.ts';

test('Codex reads native database names without an index and observes WAL changes', async () => {
  const home = mkdtempSync(join(tmpdir(), 'hearth-title-db-'));
  const db = new DatabaseSync(join(home, 'state_99.sqlite'));
  try {
    db.exec(
      'PRAGMA journal_mode=WAL; CREATE TABLE threads (id TEXT PRIMARY KEY, name TEXT, title TEXT)',
    );
    db.prepare('INSERT INTO threads VALUES (?, ?, ?)').run(
      'native',
      'Generated title',
      'First prompt',
    );
    const input = {
      kind: 'codex' as const,
      providerSessionId: 'native',
      config: { CODEX_HOME: home },
    };
    assert.deepEqual(await readAgentSessionChatTitle(input), {
      title: 'Generated title',
      source: 'native',
    });
    writeFileSync(
      join(home, 'session_index.jsonl'),
      JSON.stringify({ id: 'native', thread_name: 'Old index name' }),
    );
    db.prepare('UPDATE threads SET name = ? WHERE id = ?').run('Renamed in WAL', 'native');
    assert.equal((await readAgentSessionChatTitle(input))?.title, 'Renamed in WAL');
    assert.equal(
      await readAgentSessionChatTitle({ ...input, providerSessionId: 'other' }),
      undefined,
    );
  } finally {
    db.close();
    rmSync(home, { recursive: true, force: true });
  }
});

test('Codex falls back to the index for an older database schema', async () => {
  const home = mkdtempSync(join(tmpdir(), 'hearth-title-legacy-'));
  const db = new DatabaseSync(join(home, 'state_1.sqlite'));
  try {
    db.exec('CREATE TABLE threads (id TEXT PRIMARY KEY, title TEXT)');
    writeFileSync(
      join(home, 'session_index.jsonl'),
      JSON.stringify({ id: 'native', thread_name: 'Index title' }),
    );
    assert.equal(
      (
        await readAgentSessionChatTitle({
          kind: 'codex',
          providerSessionId: 'native',
          config: { CODEX_HOME: home },
        })
      )?.title,
      'Index title',
    );
  } finally {
    db.close();
    rmSync(home, { recursive: true, force: true });
  }
});
