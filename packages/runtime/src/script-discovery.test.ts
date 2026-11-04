import { afterEach, describe, expect, test } from 'bun:test';
import { mkdtemp, mkdir, writeFile, rm, symlink, realpath } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { ScriptWorkingDirectorySchema } from '@hearth/contracts';
import { discoverScriptCommands } from './script-discovery.ts';
import { resolveScriptWorkingDirectory } from './script-working-directory.ts';

const directories: string[] = [];
afterEach(async () => {
  await Promise.all(
    directories.splice(0).map((directory) => rm(directory, { recursive: true, force: true })),
  );
});
async function fixture(files: Record<string, string>) {
  const root = await mkdtemp(join(tmpdir(), 'hearth-discover-'));
  directories.push(root);
  for (const [file, text] of Object.entries(files)) {
    await mkdir(dirname(join(root, file)), { recursive: true });
    await writeFile(join(root, file), text);
  }
  return root;
}
const json = JSON.stringify;

describe('static command discovery', () => {
  test('bounds reads, rejects XML entities, malformed configuration and escaping symlinks', async () => {
    const outside = await fixture({ 'package.json': json({ scripts: { outside: 'exit 0' } }) });
    const root = await fixture({
      'package.json': '{broken',
      'pom.xml':
        '<!DOCTYPE x [<!ENTITY secret SYSTEM "file:///etc/passwd">]><project>&secret;</project>',
      'large/pyproject.toml': 'x'.repeat(1024 * 1024 + 1),
    });
    await symlink(outside, join(root, 'external'));
    await symlink(join(outside, 'package.json'), join(root, 'deno.json'));
    const result = await discoverScriptCommands(root);
    expect(result.candidates).toEqual([]);
    expect(result.truncated).toBe(true);
    expect(result.diagnostics.map((d) => d.code)).toContain('outside');
    expect(result.diagnostics.filter((d) => d.code === 'parse')).toHaveLength(2);
  });
});

test('resolves command cwd within each Workspace and rejects unavailable or escaping directories', async () => {
  const root = await fixture({ 'packages/app/package.json': '{}' });
  const outside = await fixture({ file: '' });
  await symlink(outside, join(root, 'escape'));
  expect(await resolveScriptWorkingDirectory(root, 'packages/app')).toBe(
    await realpath(join(root, 'packages/app')),
  );
  for (const cwd of [
    '../escape',
    '/tmp',
    'C:\\temp',
    'escape',
    'missing',
    'packages/app/package.json',
  ])
    await expect(resolveScriptWorkingDirectory(root, cwd)).rejects.toThrow();
  expect(ScriptWorkingDirectorySchema.parse('./packages//app/')).toBe('packages/app');
});
