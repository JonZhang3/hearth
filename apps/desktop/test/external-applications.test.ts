import { afterEach, describe, expect, test } from 'bun:test';
import { chmod, mkdir, mkdtemp, realpath, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

import {
  EXTERNAL_APPLICATION_DEFINITIONS,
  ExternalApplicationHost,
  parseDesktopEntry,
  parseRegistryDefaultPath,
  type ExternalApplicationHostDependencies,
} from '../src/main/external-applications';

const temporaryDirectories: string[] = [];

afterEach(async () => {
  await Promise.all(
    temporaryDirectories
      .splice(0)
      .map((directory) => rm(directory, { recursive: true, force: true })),
  );
});

describe('external applications', () => {
  test('keeps the allowlist stable and free of duplicate identifiers', () => {
    expect(EXTERNAL_APPLICATION_DEFINITIONS).toHaveLength(25);
    expect(new Set(EXTERNAL_APPLICATION_DEFINITIONS.map(({ id }) => id)).size).toBe(25);
  });

  test('requires a macOS application bundle instead of treating a CLI as an installed desktop application', async () => {
    const root = await createTemporaryDirectory();
    const applications = join(root, 'Applications');
    const binaries = join(root, 'bin');
    await mkdir(join(applications, 'Zed.app'), { recursive: true });
    await mkdir(binaries, { recursive: true });
    const code = join(binaries, 'code');
    const cursor = join(binaries, 'cursor');
    await writeFile(code, '#!/bin/sh\n');
    await writeFile(cursor, '#!/bin/sh\n');
    await chmod(code, 0o755);
    await chmod(cursor, 0o755);
    const iconPaths: string[] = [];
    const canonicalRoot = await realpath(root);
    const host = new ExternalApplicationHost(
      createDependencies({
        root,
        environment: { PATH: binaries },
        macApplicationDirectories: [applications],
        readIconDataUrl: async (path) => {
          iconPaths.push(path);
          return `data:image/png;base64,${Buffer.from(path).toString('base64')}`;
        },
      }),
    );

    const available = await host.listAvailable();
    expect(
      available
        .filter(({ id }) => id === 'cursor' || id === 'vscode' || id === 'zed')
        .map(({ id }) => id),
    ).toEqual(['zed']);
    expect(iconPaths).not.toContain(join(canonicalRoot, 'bin', 'cursor'));
    expect(iconPaths).not.toContain(join(canonicalRoot, 'bin', 'code'));
    expect(iconPaths).toContain(join(canonicalRoot, 'Applications', 'Zed.app'));
  });

  test('prefers a CLI and falls back to a macOS bundle without shell interpolation', async () => {
    const root = await createTemporaryDirectory();
    const applications = join(root, 'Applications');
    const binaries = join(root, 'bin');
    await mkdir(join(applications, 'Visual Studio Code.app'), { recursive: true });
    await mkdir(join(applications, 'Zed.app'), { recursive: true });
    await mkdir(binaries, { recursive: true });
    const code = join(binaries, 'code');
    await writeFile(code, '#!/bin/sh\n');
    await chmod(code, 0o755);
    const spawns: Array<{ command: string; args: readonly string[] }> = [];
    const canonicalRoot = await realpath(root);
    const host = new ExternalApplicationHost(
      createDependencies({
        root,
        environment: { PATH: binaries },
        macApplicationDirectories: [applications],
        spawnDetached: async (command, args) => {
          spawns.push({ command, args });
        },
      }),
    );

    await host.open('vscode', { absolutePath: "/tmp/work space/it's.ts", kind: 'file' });
    await host.open('zed', { absolutePath: '/tmp/work space', kind: 'directory' });

    expect(spawns).toEqual([
      { command: join(canonicalRoot, 'bin', 'code'), args: ["/tmp/work space/it's.ts"] },
      {
        command: '/usr/bin/open',
        args: ['-a', join(canonicalRoot, 'Applications', 'Zed.app'), '/tmp/work space'],
      },
    ]);
  });

  test('opens a file parent when launching a terminal application', async () => {
    const root = await createTemporaryDirectory();
    const applications = join(root, 'Applications');
    await mkdir(join(applications, 'Warp.app'), { recursive: true });
    const spawns: Array<{ command: string; args: readonly string[] }> = [];
    const canonicalRoot = await realpath(root);
    const host = new ExternalApplicationHost(
      createDependencies({
        root,
        macApplicationDirectories: [applications],
        spawnDetached: async (command, args) => {
          spawns.push({ command, args });
        },
      }),
    );

    await host.open('warp', { absolutePath: '/tmp/project/src/index.ts', kind: 'file' });

    expect(spawns).toEqual([
      {
        command: '/usr/bin/open',
        args: ['-a', join(canonicalRoot, 'Applications', 'Warp.app'), '/tmp/project/src'],
      },
    ]);
  });

  test('discovers and launches an allowlisted Linux Desktop Entry executable', async () => {
    const root = await createTemporaryDirectory();
    const binaries = join(root, 'bin');
    const dataDirectory = join(root, 'share');
    await mkdir(binaries, { recursive: true });
    await mkdir(join(dataDirectory, 'applications'), { recursive: true });
    const zed = join(binaries, 'zed');
    await writeFile(zed, '#!/bin/sh\n');
    await chmod(zed, 0o755);
    await writeFile(
      join(dataDirectory, 'applications', 'dev.zed.Zed.desktop'),
      ['[Desktop Entry]', 'Type=Application', `TryExec=${zed}`, `Exec=${zed} %F`].join('\n'),
    );
    const spawns: Array<{ command: string; args: readonly string[] }> = [];
    const host = new ExternalApplicationHost(
      createDependencies({
        root,
        platform: 'linux',
        linuxDataDirectories: [dataDirectory],
        spawnDetached: async (command, args) => {
          spawns.push({ command, args });
        },
      }),
    );

    const available = await host.listAvailable();
    await host.open('zed', { absolutePath: '/tmp/work space', kind: 'directory' });

    expect(available.map(({ id }) => id)).toContain('zed');
    expect(spawns).toEqual([{ command: await realpath(zed), args: ['/tmp/work space'] }]);
  });

  test('launches a Windows App Paths executable that is not available on PATH', async () => {
    const root = await createTemporaryDirectory();
    const code = join(root, 'Code.exe');
    await writeFile(code, '');
    const spawns: Array<{ command: string; args: readonly string[] }> = [];
    const host = new ExternalApplicationHost(
      createDependencies({
        root,
        platform: 'win32',
        environment: { PATH: '' },
        windowsStartMenuDirectories: [],
        runCommand: async (command, args) =>
          command === 'reg.exe' && args[1]?.toLowerCase().endsWith('\\code.exe')
            ? `    (Default)    REG_SZ    "${code}"\r\n`
            : '',
        spawnDetached: async (command, args) => {
          spawns.push({ command, args });
        },
      }),
    );

    const available = await host.listAvailable();
    await host.open('vscode', { absolutePath: 'C:\\work space\\file.ts', kind: 'file' });

    expect(available.map(({ id }) => id)).toContain('vscode');
    expect(spawns).toEqual([{ command: await realpath(code), args: ['C:\\work space\\file.ts'] }]);
  });

  test('parses only the Desktop Entry command and ignores hidden entries', () => {
    expect(
      parseDesktopEntry(
        [
          '[Desktop Entry]',
          'Type=Application',
          'TryExec=/opt/zed/zed',
          'Exec=/opt/zed/zed --foreground %F',
        ].join('\n'),
      ),
    ).toEqual({ exec: '/opt/zed/zed', tryExec: '/opt/zed/zed', hidden: false });
    expect(
      parseDesktopEntry('[Desktop Entry]\nType=Application\nHidden=true\nExec=code %F'),
    ).toMatchObject({ hidden: true });
    expect(parseDesktopEntry('[Desktop Entry]\nType=Link\nExec=code %F')).toBeUndefined();
  });

  test('parses and expands a Windows App Paths default value', () => {
    expect(
      parseRegistryDefaultPath(
        '    (Default)    REG_EXPAND_SZ    "%LOCALAPPDATA%\\Programs\\Code.exe"\r\n',
        { LOCALAPPDATA: 'C:\\Users\\test\\AppData\\Local' },
      ),
    ).toBe('C:\\Users\\test\\AppData\\Local\\Programs\\Code.exe');
  });
});

async function createTemporaryDirectory(): Promise<string> {
  const directory = await mkdtemp(join(tmpdir(), 'hearth-external-apps-'));
  temporaryDirectories.push(directory);
  return directory;
}

function createDependencies(input: {
  root: string;
  platform?: NodeJS.Platform;
  environment?: NodeJS.ProcessEnv;
  macApplicationDirectories?: readonly string[];
  windowsStartMenuDirectories?: readonly string[];
  linuxDataDirectories?: readonly string[];
  runCommand?: ExternalApplicationHostDependencies['runCommand'];
  readIconDataUrl?: ExternalApplicationHostDependencies['readIconDataUrl'];
  spawnDetached?: ExternalApplicationHostDependencies['spawnDetached'];
}): ExternalApplicationHostDependencies {
  return {
    platform: input.platform ?? 'darwin',
    environment: input.environment ?? {},
    homeDirectory: input.root,
    macApplicationDirectories: input.macApplicationDirectories,
    windowsStartMenuDirectories: input.windowsStartMenuDirectories,
    linuxDataDirectories: input.linuxDataDirectories,
    runCommand: input.runCommand ?? (async () => ''),
    readShortcutTarget: async () => undefined,
    readIconDataUrl: input.readIconDataUrl ?? (async () => null),
    spawnDetached: input.spawnDetached ?? (async () => undefined),
    openPath: async () => '',
    showItemInFolder: () => undefined,
  };
}
