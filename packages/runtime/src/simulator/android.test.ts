import type { SimulatorDevice } from '@hearth/contracts';
import type { SimulatorCommands } from './command';
import { expect, test, spyOn } from 'bun:test';

import { AndroidSimulatorDriver } from './android';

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
