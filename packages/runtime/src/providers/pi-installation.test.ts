import { expect, test } from 'bun:test';
import { mkdtemp, mkdir, writeFile, chmod, symlink, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { resolvePiInstallation } from './pi-installation.ts';

test('Pi installation resolution follows only the chosen CLI and rechecks upgrades', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hearth-pi-install-'));
  const packageRoot = join(root, 'install');
  const executable = join(packageRoot, 'dist', 'cli.js');
  try {
    for (const path of ['dist', 'dist/core', 'dist/extensions/mcp'])
      await mkdir(join(packageRoot, path), { recursive: true });
    await writeFile(executable, '#!/usr/bin/env node\n');
    await chmod(executable, 0o755);
    await symlink(executable, join(root, 'pi'));
    const manifest = (version: string) =>
      writeFile(
        join(packageRoot, 'package.json'),
        JSON.stringify({ name: '@earendil-works/pi-coding-agent', version }),
      );
    await manifest('0.87.1');
    await expect(resolvePiInstallation(join(root, 'pi'), {})).rejects.toThrow('Upgrade');
    await manifest('1.2.0');
    await expect(resolvePiInstallation(join(root, 'pi'), {})).rejects.toThrow(
      'missing dist/index.js',
    );
    for (const path of [
      'dist/index.js',
      'dist/core/session-manager.js',
      'dist/core/auth-storage.js',
      'dist/extensions/mcp/config.js',
      'dist/extensions/mcp/index.js',
      'dist/extensions/mcp/oauth.js',
    ])
      await writeFile(join(packageRoot, path), '');
    expect(await resolvePiInstallation('pi', { PATH: root })).toBe(
      packageRoot.replace('/var/', '/private/var/'),
    );
    expect(await resolvePiInstallation('./pi', {}, root)).toBe(
      await resolvePiInstallation(join(root, 'pi'), {}),
    );
    await rm(executable);
    await expect(resolvePiInstallation(join(root, 'pi'), process.env)).rejects.toThrow(
      'unavailable',
    );
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});
