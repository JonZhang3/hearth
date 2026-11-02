import { describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import { createHash } from 'node:crypto';
import * as path from 'node:path';
import { fileURLToPath } from 'node:url';
import { runInNewContext } from 'node:vm';
import { EventEmitter } from 'node:events';

const desktopRoot = fileURLToPath(new URL('../', import.meta.url));

describe('DOM fixture exit cleanup', () => {
  for (const result of ['PASS', 'FAIL']) {
    for (const locked of [false, true]) {
      test(`${result} keeps its exit status when the profile is ${locked ? 'locked' : 'available'}`, async () => {
        const directory = path.resolve('fixture-temp/hearth-ui-fixture-owned');
        const removals: string[] = [];
        const warnings: unknown[][] = [];
        const exitErrors: unknown[] = [];
        const exits: number[] = [];
        const app = Object.assign(new EventEmitter(), {
          setName() {},
          setPath() {},
          whenReady: () => Promise.resolve(),
          exit(code: number) {
            exits.push(code);
            try {
              app.emit('quit');
            } catch (error) {
              exitErrors.push(error);
              throw error;
            }
          },
        });
        class Window extends EventEmitter {
          webContents = new EventEmitter();
          isDestroyed() {
            return false;
          }
          destroy() {
            this.emit('closed');
          }
          async loadURL() {
            for (const handler of this.webContents.listeners('console-message'))
              await handler({ message: `HEADER_TOOLBAR:${result}` });
          }
        }
        runInNewContext(
          readFileSync(path.join(desktopRoot, 'test/browser-fixture.electron.cjs'), 'utf8'),
          {
            process: { argv: ['electron', 'fixture', 'header-toolbar'], env: {} },
            console: { log() {}, error() {}, warn: (...args: unknown[]) => warnings.push(args) },
            setTimeout: () => 1,
            clearTimeout() {},
            require: (name: string) => {
              if (name === 'electron') return { app, BrowserWindow: Window };
              if (name === 'node:path') return path;
              if (name === 'node:os') return { tmpdir: () => path.dirname(directory) };
              if (name === 'node:fs')
                return {
                  mkdtempSync: () => directory,
                  rmSync: (target: string) => {
                    removals.push(target);
                    if (locked)
                      throw Object.assign(new Error('Profile is still in use'), { code: 'EPERM' });
                  },
                };
              throw new Error(`Unexpected module: ${name}`);
            },
          },
        );
        await new Promise<void>((resolve) => setImmediate(resolve));
        expect(exits).toEqual([result === 'PASS' ? 0 : 1]);
        expect(exitErrors).toEqual([]);
        expect(removals).toEqual([directory]);
        expect(warnings).toHaveLength(locked ? 1 : 0);
        if (locked) expect(String(warnings[0]![0])).toContain(directory);
      });
    }
  }
});

describe('macOS signing compatibility', () => {
  for (const [identity, qualifier] of [
    ['Developer ID Application: Example (TEAMID)', 'Example (TEAMID)'],
    ['Example (TEAMID)', 'Example (TEAMID)'],
    ['0123456789ABCDEF0123456789ABCDEF01234567', '0123456789ABCDEF0123456789ABCDEF01234567'],
    ['-', '-'],
  ]) {
    test(`preserves codesign identity and supplies a builder qualifier: ${identity}`, async () => {
      const commands: string[][] = [];
      const module = { exports: {} as any };
      runInNewContext(readFileSync(path.join(desktopRoot, 'electron-builder.config.cjs'), 'utf8'), {
        module,
        __dirname: desktopRoot,
        process: {
          platform: 'darwin',
          execPath: process.execPath,
          env: {
            HEARTH_MAC_SIGN_IDENTITY: ` ${identity} `,
            HEARTH_MAC_NOTARY_KEYCHAIN_PROFILE: 'test-profile',
          },
        },
        require: Object.assign(
          (name: string) => {
            if (name === 'node:path') return path;
            if (name === 'node:child_process')
              return {
                execFileSync: (command: string, args: string[]) =>
                  commands.push([command, ...args]),
              };
            if (name === 'electron-builder') return { Arch: { 3: 'arm64' } };
            if (name === '@electron/notarize') return { notarize: async () => {} };
            throw new Error(`Unexpected module: ${name}`);
          },
          { resolve: () => '/test/font-list/index.js' },
        ),
      });
      const config = module.exports;
      expect(config.mac.identity).toBe(qualifier);
      await config.afterPack({ electronPlatformName: 'darwin', appOutDir: '/test/out', arch: 3 });
      const signatures = commands.filter(([command]) => command === 'codesign');
      expect(signatures).toHaveLength(3);
      for (const command of signatures)
        expect(command[command.indexOf('--sign') + 1]).toBe(identity);
    });
  }
});

test('development launcher passes the validated macOS bundle to electron-vite', () => {
  const launches: Array<{ env: Record<string, string> }> = [];
  const probes: string[] = [];
  const script = path.resolve(desktopRoot, '../../scripts/run-desktop-dev.cjs');
  runInNewContext(readFileSync(script, 'utf8'), {
    __dirname: path.dirname(script),
    console,
    process: {
      platform: 'darwin',
      arch: 'arm64',
      execPath: process.execPath,
      argv: ['node', script],
      env: { ELECTRON_EXEC_PATH: '/stale/electron', ELECTRON_RUN_AS_NODE: '1' },
    },
    require: (name: string) => {
      if (name === 'node:path') return path;
      if (name === 'node:crypto') return { createHash };
      if (name === 'node:module')
        return {
          createRequire: () => (name: string) =>
            name === 'electron/package.json'
              ? { version: '43.4.1' }
              : '/vendor/Electron.app/Contents/MacOS/Electron',
        };
      if (name === 'node:fs')
        return {
          existsSync: () => false,
          readFileSync: () => 'fixture',
          mkdirSync() {},
          cpSync() {},
          writeFileSync() {},
        };
      if (name === 'node:child_process')
        return {
          execFileSync: (command: string, args: string[]) => {
            if (args[0] === '-p') {
              probes.push(command);
              return '43.4.1';
            }
            return '';
          },
          spawn: (_command: string, _args: string[], options: { env: Record<string, string> }) => {
            launches.push(options);
            return { once() {} };
          },
        };
      throw new Error(`Unexpected module: ${name}`);
    },
  });
  expect(probes).toHaveLength(1);
  expect(launches).toHaveLength(1);
  expect(launches[0]!.env.ELECTRON_EXEC_PATH).toBe(probes[0]);
  expect(probes[0]!.split(path.sep)).toContain('.electron-dev');
  expect(launches[0]!.env.ELECTRON_RUN_AS_NODE).toBeUndefined();
});
