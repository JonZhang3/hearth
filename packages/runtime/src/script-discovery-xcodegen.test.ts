import { afterEach, expect, test } from 'bun:test';
import { chmod, mkdtemp, mkdir, readFile, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { spawnSync } from 'node:child_process';
import { discoverScriptCommands } from './script-discovery.ts';

const roots: string[] = [];
afterEach(async () => {
  await Promise.all(roots.splice(0).map((root) => rm(root, { recursive: true, force: true })));
});
async function fixture(files: Record<string, string>) {
  const root = await mkdtemp(join(tmpdir(), 'hearth-xcodegen-'));
  roots.push(root);
  for (const [file, content] of Object.entries(files)) {
    const path = join(root, file);
    await mkdir(join(path, '..'), { recursive: true });
    await writeFile(path, content);
  }
  return root;
}
const spec = {
  name: 'Sample App',
  targets: { App: { type: 'application', platform: 'iOS' } },
  schemes: { App: { build: { targets: { App: 'all' } }, run: { config: 'Debug' } } },
};

test('discovers XcodeGen source specs without generating ignored projects or inventing tests', async () => {
  const root = await fixture({
    'apps/ios/.gitignore': '*.xcodeproj\n',
    'apps/ios/project.yml': JSON.stringify(spec),
  });
  const result = await discoverScriptCommands(root, 'darwin');
  expect(result.candidates.map((candidate) => candidate.name)).toEqual([
    'App: build',
    'App: run (Simulator)',
  ]);
  expect(result.candidates[0]).toMatchObject({
    workingDirectory: 'apps/ios',
    sources: ['apps/ios/project.yml'],
    command:
      "xcodegen generate --spec project.yml && xcodebuild -project 'Sample App.xcodeproj' -scheme App -destination 'generic/platform=iOS Simulator' build",
  });
  expect(result.candidates[1]?.needsInput).toBe(false);
  expect(result.candidates[1]?.command.length).toBeLessThan(4000);
});

test('recognizes explicit tests and test plans, and gates Simulator commands on macOS', async () => {
  for (const testAction of [
    { targets: ['AppTests'] },
    { testPlans: [{ path: 'App.xctestplan' }] },
  ]) {
    const root = await fixture({
      'project.yaml': JSON.stringify({
        ...spec,
        targets: { ...spec.targets, AppTests: { type: 'bundle.unit-test', platform: 'iOS' } },
        schemes: { App: { ...spec.schemes.App, test: testAction } },
      }),
    });
    const result = await discoverScriptCommands(root, 'darwin');
    expect(result.candidates.find((candidate) => candidate.name === 'App: test')).toMatchObject({
      command:
        "xcodegen generate --spec project.yaml && xcodebuild -project 'Sample App.xcodeproj' -scheme App -destination <destination> test",
      needsInput: true,
    });
    const linux = await discoverScriptCommands(root, 'linux');
    expect(linux.candidates.some((candidate) => candidate.name.includes('run'))).toBe(false);
    expect(linux.candidates.every((candidate) => candidate.notes.includes('platform'))).toBe(true);
  }
});

test('does not duplicate generated schemes or guess dynamic and non-app launch targets', async () => {
  const root = await fixture({
    'project.json': JSON.stringify(spec),
    'Sample App.xcodeproj/xcshareddata/xcschemes/App.xcscheme': '<Scheme/>',
    'Sample App.xcodeproj/xcshareddata/xcschemes/Other.xcscheme': '<Scheme/>',
  });
  const result = await discoverScriptCommands(root, 'darwin');
  expect(result.candidates.filter((candidate) => candidate.name === 'App: build')).toHaveLength(1);
  expect(result.candidates.some((candidate) => candidate.name === 'Other: build')).toBe(true);
  for (const data of [
    { ...spec, include: 'base.yml' },
    { ...spec, name: '${PROJECT_NAME}' },
    { unrelated: true },
  ]) {
    const result = await discoverScriptCommands(
      await fixture({ 'project.yml': JSON.stringify(data) }),
      'darwin',
    );
    expect(result.candidates).toHaveLength(0);
  }
  const library = await discoverScriptCommands(
    await fixture({
      'project.yml': JSON.stringify({
        ...spec,
        targets: { App: { type: 'framework', platform: 'iOS' } },
      }),
    }),
    'darwin',
  );
  expect(library.candidates.map((candidate) => candidate.name)).toEqual(['App: build']);
});

test.skipIf(process.platform !== 'darwin')(
  'Simulator commands resolve actual products and stop before launch on failures',
  async () => {
    const root = await fixture({ 'project.yml': JSON.stringify(spec) });
    const bin = join(root, 'bin');
    await mkdir(bin);
    const log = join(root, 'calls.jsonl');
    const product = join(root, "custom products '$literal", 'Renamed.app');
    await mkdir(product, { recursive: true });
    await writeFile(
      join(product, 'Info.plist'),
      JSON.stringify({ CFBundleIdentifier: 'example.actual' }),
    );
    const device = '12345678-1234-1234-1234-123456789ABC';
    const mock = `#!${process.execPath}
import { appendFileSync } from 'node:fs';
import { basename } from 'node:path';
const tool = basename(process.argv[1]);
const args = process.argv.slice(2);
appendFileSync(process.env.CALL_LOG, JSON.stringify([tool, ...args]) + '\\n');
if (tool === 'xcrun' && args[1] === 'list') {
  const mode = process.env.DEVICES;
  const devices = mode === 'none' ? [] : [{
    udid: '${device}', name: 'iPhone', isAvailable: true,
    state: mode === 'shutdown' ? 'Shutdown' : 'Booted'
  }];
  if (mode === 'many' || mode === 'invalid') devices.push({
    udid: 'ABCDEF12-1234-1234-1234-123456789ABC', name: 'iPad',
    isAvailable: true, state: 'Booted'
  });
  devices.push({ udid: 'unavailable', isAvailable: false, state: 'Booted', name: 'Unavailable' });
  console.log(JSON.stringify({ devices: {
    'com.apple.CoreSimulator.SimRuntime.iOS-27-0': devices,
    'com.apple.CoreSimulator.SimRuntime.watchOS-27-0': [{
      udid: 'watch', name: 'Watch', state: 'Booted', isAvailable: true
    }]
  }}));
}
if (process.env.FAIL === tool + ':' + (tool === 'xcrun' ? args[1] : args.at(-1))) process.exit(7);
if (tool === 'xcodebuild' && args.includes('-showBuildSettings')) {
  console.log(JSON.stringify([
    { target: 'Dependency', buildSettings: {} },
    { target: process.env.MISSING_TARGET ? 'Other' : 'App', buildSettings: {
      TARGET_BUILD_DIR: ${JSON.stringify(join(product, '..'))},
      FULL_PRODUCT_NAME: 'Renamed.app'
    }}
  ]));
}
`;
    for (const tool of ['xcodegen', 'xcodebuild', 'xcrun']) {
      await writeFile(join(bin, tool), mock);
      await chmod(join(bin, tool), 0o755);
    }
    const result = await discoverScriptCommands(root, 'darwin');
    const command = result.candidates.find((candidate) => candidate.name.includes('run'))!.command;
    for (const scenario of [
      'success',
      'shutdown',
      'none',
      'many',
      'invalid',
      'boot',
      'build',
      'install',
      'missing',
    ]) {
      await writeFile(log, '');
      const execution = spawnSync('/bin/sh', ['-c', command], {
        cwd: root,
        encoding: 'utf8',
        input: scenario === 'many' ? '2\n' : '999\n',
        env: {
          ...process.env,
          PATH: `${bin}:/usr/bin:/bin`,
          CALL_LOG: log,
          DEVICES: scenario,
          FAIL:
            scenario === 'build'
              ? 'xcodebuild:build'
              : scenario === 'install'
                ? 'xcrun:install'
                : scenario === 'boot'
                  ? 'xcrun:bootstatus'
                  : '',
          MISSING_TARGET: scenario === 'missing' ? '1' : '',
        },
      });
      const calls = (await readFile(log, 'utf8'))
        .trim()
        .split('\n')
        .map((line) => JSON.parse(line));
      if (['success', 'shutdown', 'many'].includes(scenario)) {
        const selectedDevice =
          scenario === 'many' ? 'ABCDEF12-1234-1234-1234-123456789ABC' : device;
        expect(execution.status).toBe(0);
        expect(calls).toContainEqual(['xcrun', 'simctl', 'bootstatus', selectedDevice, '-b']);
        expect(calls).toContainEqual(['xcrun', 'simctl', 'install', selectedDevice, product]);
        expect(calls.at(-1)).toEqual([
          'xcrun',
          'simctl',
          'launch',
          '--console-pty',
          '--terminate-running-process',
          selectedDevice,
          'example.actual',
        ]);
      } else {
        expect(execution.status).not.toBe(0);
        expect(calls.some((call) => call[2] === 'launch')).toBe(false);
        if (scenario === 'none' || scenario === 'invalid') expect(calls).toHaveLength(1);
        if (scenario === 'boot') expect(calls).toHaveLength(2);
      }
    }
  },
);
