import { expect, test } from 'bun:test';
import { mkdtemp, mkdir, writeFile, chmod, symlink, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { resolvePiInstallation } from './pi-installation.ts';
import { resolveProviderLaunch } from '../provider-command.ts';
import { execFileSync } from 'node:child_process';

test.skipIf(process.platform !== 'win32')(
  'Windows npm Pi resolves its own modules and launches the CLI directly with literal arguments',
  async () => {
    const root = await mkdtemp(join(tmpdir(), 'hearth pi windows '));
    const installation = join(root, 'node_modules', '@earendil-works', 'pi-coding-agent');
    try {
      await mkdir(installation, { recursive: true });
      await writeFile(join(root, 'pi'), '#!/bin/sh\nexit 1\n');
      await writeFile(join(root, 'pi.cmd'), '@echo off\r\nexit /b 1\r\n');
      await writeFile(
        join(installation, 'package.json'),
        JSON.stringify({
          name: '@earendil-works/pi-coding-agent',
          version: '1.2.0',
          bin: { pi: 'dist/cli.js' },
        }),
      );
      for (const file of [
        'dist/cli.js',
        'dist/index.js',
        'dist/core/session-manager.js',
        'dist/core/auth-storage.js',
        'dist/extensions/mcp/config.js',
        'dist/extensions/mcp/index.js',
        'dist/extensions/mcp/oauth.js',
      ]) {
        await mkdir(join(installation, file, '..'), { recursive: true });
        await writeFile(
          join(installation, file),
          'console.log(JSON.stringify(process.argv.slice(2)))',
        );
      }
      const env = { ...process.env };
      const pathKey = Object.keys(env).find((key) => key.toUpperCase() === 'PATH')!;
      const path = env[pathKey];
      delete env[pathKey];
      env.Path = `${root};${path}`;
      expect(await resolvePiInstallation('pi', env)).toBe(installation);
      expect(await resolvePiInstallation(join(root, 'pi.cmd'), env)).toBe(installation);
      const launch = await resolveProviderLaunch('pi', '@earendil-works/pi-coding-agent', env);
      const args = ['with spaces', '&echo injected', '"quoted"'];
      expect(
        JSON.parse(
          execFileSync(launch.command, [...launch.args, ...args], {
            env,
            encoding: 'utf8',
            windowsHide: true,
          }),
        ),
      ).toEqual(args);
    } finally {
      await rm(root, { recursive: true, force: true });
    }
  },
);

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
