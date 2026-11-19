/** Export the original empty database schema; this is a development tool, not a native runtime dependency. */
import { RuntimeStorage } from '../../../packages/runtime/src/storage.ts';
import { DatabaseSync } from 'node:sqlite';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = mkdtempSync(join(tmpdir(), 'hearth-native-schema-export-'));
try {
  const path = join(root, 'reference.sqlite');
  const runtime = new RuntimeStorage(path);
  runtime.close();
  const database = new DatabaseSync(path);
  try {
    const objects = database.prepare("SELECT sql FROM sqlite_schema WHERE sql IS NOT NULL AND name NOT LIKE 'sqlite_%' ORDER BY rowid").all() as Array<{ sql: string }>;
    const versions = database.prepare('SELECT version FROM schema_migrations ORDER BY version').all() as Array<{ version: number }>;
    const navigation = database.prepare('SELECT version FROM chat_navigation_schema ORDER BY version').all() as Array<{ version: number }>;
    if (versions.length !== 25 || versions.some((row, i) => row.version !== i + 1)) throw new Error('Review the native migration boundary before changing its schema version.');
    const sql = [
      '-- Generated from packages/runtime/src/storage.ts and its navigation/sidebar constructors.',
      '-- Regenerate: node apps/desktop-native/scripts/export-sqlite-schema.ts',
      '-- Fresh databases only. Existing databases require their actual data migrations.',
      ...objects.map(({ sql }) => `${sql};`),
      ...versions.map(({ version }) => `INSERT INTO schema_migrations(version, applied_at) VALUES (${version}, datetime('now'));`),
      ...navigation.map(({ version }) => `INSERT INTO chat_navigation_schema(version) VALUES (${version});`),
      '',
    ].join('\n\n');
    writeFileSync(fileURLToPath(new URL('../internal/runtime/sqlite_schema_v25.sql', import.meta.url)), sql);
    console.log(`Exported ${objects.length} original schema objects.`);
  } finally {
    database.close();
  }
} finally {
  rmSync(root, { recursive: true, force: true });
}
