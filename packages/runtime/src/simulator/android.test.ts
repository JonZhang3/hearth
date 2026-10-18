import { expect, test, spyOn, jest } from 'bun:test';
import { EventEmitter } from 'node:events';
import { PassThrough } from 'node:stream';
import { AndroidSimulatorDriver, androidToolCandidates, androidDisplayGeometry } from './android';
import type { SimulatorDevice } from '@hearth/contracts';
import type { SimulatorCommands } from './command';

test('failed UP and release commands retain the contact for later teardown retries', async () => {
  const driver = new AndroidSimulatorDriver();
  const native = driver as unknown as {
    adb: string;
    executable(paths: string[]): Promise<string>;
    commands: SimulatorCommands;
  };
  native.adb = '/sdk/adb';
  const tool = spyOn(native, 'executable').mockResolvedValue('/sdk/adb');
  let failUp = true;
  const events: string[][] = [];
  const run = spyOn(native.commands, 'run').mockImplementation(async (_path, args) => {
    if (args.includes('emu')) return Buffer.from('Pixel\nOK\n');
    if (args.includes('getprop'))
      return Buffer.from('[ro.boot.qemu]: [1]\n[sys.boot_completed]: [1]\n');
    if (args.includes('dumpsys'))
      return Buffer.from(
        'mOverrideDisplayInfo=DisplayInfo{displayId 0, real 1080 x 2400, rotation 0}',
      );
    events.push(args.slice(-4));
    if (args.includes('UP') && failUp) throw new Error('UP was not delivered');
    return Buffer.alloc(0);
  });
  const device: SimulatorDevice = {
    id: 'Pixel',
    nativeId: 'Pixel',
    name: 'Pixel',
    platform: 'android',
    osVersion: '15',
    state: 'running',
    transportId: 'emulator-5554:7',
    capabilities: ['touch'],
  };
  try {
    await driver.input(device, {
      kind: 'touch',
      phase: 'down',
      x: 100,
      y: 200,
      width: 1080,
      height: 2400,
    });
    await expect(
      driver.input(device, {
        kind: 'touch',
        phase: 'up',
        x: 150,
        y: 250,
        width: 1080,
        height: 2400,
      }),
    ).rejects.toThrow('not delivered');
    await expect(driver.input(device, { kind: 'release' })).rejects.toThrow('not delivered');
    failUp = false;
    await driver.input(device, { kind: 'release' });
    await driver.input(device, { kind: 'release' });
    expect(events).toEqual([
      ['motionevent', 'DOWN', '100', '200'],
      ['motionevent', 'UP', '150', '250'],
      ['motionevent', 'UP', '150', '250'],
      ['motionevent', 'UP', '150', '250'],
    ]);
    await driver.input(device, {
      kind: 'touch',
      phase: 'down',
      x: 100,
      y: 200,
      width: 1080,
      height: 2400,
    });
    await driver.input(device, {
      kind: 'touch',
      phase: 'up',
      x: 100,
      y: 200,
      width: 1080,
      height: 2400,
    });
    const count = events.length;
    await driver.input(device, { kind: 'release' });
    expect(events).toHaveLength(count);
  } finally {
    run.mockRestore();
    tool.mockRestore();
    await driver.close();
  }
});

test('Android geometry prefers the default display logical override over physical and external displays', () => {
  expect(
    androidDisplayGeometry(`
    mBaseDisplayInfo=DisplayInfo{"Built-in Screen", displayId 0, real 1080 x 2400, rotation 0}
    mOverrideDisplayInfo=DisplayInfo{"External", displayId 1, real 800 x 600, rotation 0}
    mOverrideDisplayInfo=DisplayInfo{"Built-in Screen", displayId 0, real 2400 x 1080, rotation 1}
  `),
  ).toEqual({ width: 2400, height: 1080, rotation: 1 });
  expect(
    androidDisplayGeometry(
      'mBaseDisplayInfo=DisplayInfo{"Built-in Screen, displayId 0", real 1080 x 2400, rotation 2}',
    ),
  ).toEqual({ width: 1080, height: 2400, rotation: 2 });
  expect(() =>
    androidDisplayGeometry(
      'mDisplayInfo=DisplayInfo{"External", displayId 1, real 800 x 600, rotation 0}',
    ),
  ).toThrow('unavailable');
});

test('Android rotation recreates the encoder and maps touches to current logical coordinates', async () => {
  jest.useFakeTimers();
  const driver = new AndroidSimulatorDriver();
  const native = driver as unknown as {
    adb: string;
    executable(paths: string[]): Promise<string>;
    commands: SimulatorCommands;
  };
  native.adb = '/sdk/adb';
  const tool = spyOn(native, 'executable').mockResolvedValue('/sdk/adb');
  let width = 1080,
    height = 2400,
    rotation = 0;
  const calls: string[][] = [];
  const run = spyOn(native.commands, 'run').mockImplementation(async (_path, args) => {
    calls.push(args);
    return Buffer.from(
      args.includes('emu')
        ? 'Pixel\nOK\n'
        : args.includes('getprop')
          ? '[ro.boot.qemu]: [1]\n[sys.boot_completed]: [1]\n'
          : args.includes('dumpsys')
            ? `mOverrideDisplayInfo=DisplayInfo{"Built-in Screen", displayId 0, real ${width} x ${height}, rotation ${rotation}}`
            : '',
    );
  });
  const children: any[] = [];
  const arguments_: string[][] = [];
  let spawned = () => {};
  const spawn = spyOn(native.commands, 'spawn').mockImplementation((_path, args) => {
    arguments_.push(args);
    const child = Object.assign(new EventEmitter(), {
      stdout: new PassThrough(),
      stderr: new PassThrough(),
      exitCode: null as number | null,
    });
    children.push(child);
    spawned();
    return child as any;
  });
  const stop = spyOn(native.commands.processes, 'stop').mockImplementation(async (child: any) => {
    child.exitCode = 0;
    child.emit('close', 0);
  });
  const device: SimulatorDevice = {
    id: 'Pixel',
    nativeId: 'Pixel',
    name: 'Pixel',
    platform: 'android',
    osVersion: '15',
    state: 'running',
    transportId: 'emulator-5554:7',
    capabilities: ['touch', 'video'],
  };
  let release: (() => Promise<void>) | undefined;
  const failures: Error[] = [];
  const frames: unknown[] = [];
  const bytes = Buffer.from([
    0, 0, 1, 0x67, 0x64, 0, 0x28, 0, 0, 1, 0x68, 0x80, 0, 0, 1, 0x65, 0x80, 0, 0, 1, 0x41, 0x80, 0,
    0, 1, 0x41, 0x80,
  ]);
  try {
    release = await driver.stream(
      device,
      (frame) => frames.push(frame),
      (error) => failures.push(error),
    );
    expect(arguments_[0]).toContain('--size=648x1440');
    children[0].stdout.emit('data', bytes);
    await driver.input(device, {
      kind: 'touch',
      phase: 'down',
      x: 324,
      y: 720,
      width: 648,
      height: 1440,
    });
    width = 2400;
    height = 1080;
    rotation = 1;
    await expect(
      driver.input(device, {
        kind: 'touch',
        phase: 'down',
        x: 324,
        y: 720,
        width: 648,
        height: 1440,
      }),
    ).rejects.toThrow('rotated');
    expect(calls.at(-1)?.slice(-4)).toEqual(['motionevent', 'UP', '540', '1200']);
    const restarted = new Promise<void>((resolve) => {
      spawned = resolve;
    });
    jest.advanceTimersByTime(1000);
    await restarted;
    expect(stop).toHaveBeenCalledTimes(1);
    expect(arguments_[1]).toContain('--size=1440x648');
    const count = frames.length;
    children[0].stdout.emit('data', bytes);
    expect(frames.length).toBe(count);
    children[1].stdout.emit('data', bytes);
    await driver.input(device, {
      kind: 'touch',
      phase: 'down',
      x: 720,
      y: 324,
      width: 1440,
      height: 648,
    });
    expect(calls.at(-1)?.slice(-4)).toEqual(['motionevent', 'DOWN', '1200', '540']);
    // A half-turn also requires a new segment even though its dimensions are unchanged.
    rotation = 3;
    const turned = new Promise<void>((resolve) => {
      spawned = resolve;
    });
    await Promise.resolve();
    jest.advanceTimersByTime(1000);
    await turned;
    expect(children).toHaveLength(3);
    await release();
    jest.advanceTimersByTime(5000);
    expect(children).toHaveLength(3);
    expect(failures).toEqual([]);
  } finally {
    await release?.();
    run.mockRestore();
    spawn.mockRestore();
    stop.mockRestore();
    tool.mockRestore();
    await driver.close();
    jest.useRealTimers();
  }
});

test('SDK candidates use Windows extensions, delimiters and default directories', () => {
  const candidates = androidToolCandidates(
    'win32',
    {
      ANDROID_HOME: 'D:\\SDK',
      LOCALAPPDATA: 'C:\\Users\\Jon\\AppData\\Local',
      PATH: 'D:\\tools;E:\\bin',
    },
    'C:\\Users\\Jon',
  );
  expect(candidates.adb).toContain('D:\\SDK\\platform-tools\\adb.exe');
  expect(candidates.adb).toContain('E:\\bin\\adb.exe');
  expect(candidates.emulator).toContain(
    'C:\\Users\\Jon\\AppData\\Local\\Android\\Sdk\\emulator\\emulator.exe',
  );
  expect(androidToolCandidates('linux', {}, '/home/jon').adb).toContain(
    '/home/jon/Android/Sdk/platform-tools/adb',
  );
  expect(androidToolCandidates('darwin', {}, '/Users/jon').adb).toContain(
    '/Users/jon/Library/Android/sdk/platform-tools/adb',
  );
});

test('input validates only the selected transport and refuses a changed AVD', async () => {
  const driver = new AndroidSimulatorDriver();
  const internals = driver as unknown as {
    adb: string;
    executable(paths: string[]): Promise<string>;
    commands: SimulatorCommands;
  };
  internals.adb = '/sdk/adb';
  const executable = spyOn(internals, 'executable').mockResolvedValue('/sdk/adb');
  const discovery = spyOn(driver, 'discover').mockImplementation(async () => {
    throw new Error('Input must not scan all devices');
  });
  let name = 'Pixel';
  const calls: string[][] = [];
  const command = spyOn(internals.commands, 'run').mockImplementation(async (_path, args) => {
    calls.push(args);
    if (args.includes('emu')) return Buffer.from(`${name}\nOK\n`);
    if (args.includes('getprop'))
      return Buffer.from('[ro.boot.qemu]: [1]\n[sys.boot_completed]: [1]\n');
    return Buffer.from('');
  });
  const device: SimulatorDevice = {
    id: 'local:android:Pixel',
    nativeId: 'Pixel',
    platform: 'android',
    name: 'Pixel',
    osVersion: '15',
    state: 'running',
    capabilities: ['home'],
    transportId: 'emulator-5554:7',
  };
  try {
    await driver.input(device, { kind: 'button', button: 'home' });
    await driver.input(device, { kind: 'button', button: 'home' });
    expect(discovery).not.toHaveBeenCalled();
    expect(calls.every((args) => args[0] === '-t' && args[1] === '7')).toBe(true);
    expect(calls.filter((args) => args.includes('input'))).toHaveLength(2);
    name = 'AnotherAVD';
    await expect(driver.input(device, { kind: 'button', button: 'home' })).rejects.toThrow(
      'transport changed',
    );
    expect(calls.filter((args) => args.includes('input'))).toHaveLength(2);
  } finally {
    executable.mockRestore();
    discovery.mockRestore();
    command.mockRestore();
    await driver.close();
  }
});

test('tool verification reuses unchanged identity and rejects replacement bytes', async () => {
  const { mkdtemp, writeFile, rm } = await import('node:fs/promises');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const directory = await mkdtemp(join(tmpdir(), 'hearth-android-tools-'));
  const path = join(directory, 'adb');
  const driver = new AndroidSimulatorDriver();
  const internals = driver as unknown as {
    executable(paths: string[]): Promise<string>;
    hashes: Map<string, unknown>;
  };
  try {
    await writeFile(path, 'original', { mode: 0o700 });
    const resolved = await internals.executable([path]);
    const verified = internals.hashes.get(resolved);
    await internals.executable([path]);
    expect(internals.hashes.get(resolved)).toBe(verified);
    await writeFile(path, 'replaced executable');
    await expect(internals.executable([path])).rejects.toThrow('Android tools changed');
    await expect(internals.executable([path])).rejects.toThrow('Android tools changed');
  } finally {
    await driver.close();
    await rm(directory, { recursive: true, force: true });
  }
});
