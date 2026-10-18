import { createHash } from 'node:crypto';
import { access, readFile, realpath, stat } from 'node:fs/promises';
import { constants } from 'node:fs';
import { homedir } from 'node:os';
import { join, win32, posix } from 'node:path';
import type { ChildProcess } from 'node:child_process';
import type { SimulatorAction, SimulatorDevice, SimulatorEnvironment } from '@hearth/contracts';
import { HearthRuntimeError } from '../errors.ts';
import { SimulatorCommands } from './command.ts';
import type { SimulatorDriver } from './driver.ts';
import type { SimulatorVideoFrame } from './native-client.ts';
import { H264AccessUnits } from './video.ts';

interface AndroidDisplay {
  width: number;
  height: number;
  rotation: number;
}

/** WindowManager's override describes current logical coordinates, including rotation. */
export function androidDisplayGeometry(output: string): AndroidDisplay {
  const entries = [
    ...output.matchAll(
      /(mOverrideDisplayInfo|mDisplayInfo|mBaseDisplayInfo)=DisplayInfo\{([^\n]*)/g,
    ),
  ];
  for (const kind of ['mOverrideDisplayInfo', 'mDisplayInfo', 'mBaseDisplayInfo']) {
    for (const [, key, info] of entries) {
      if (key !== kind || !/\bdisplayId\s+0\b/.test(info!)) continue;
      const size = /\breal\s+(\d+)\s*x\s*(\d+)/.exec(info!);
      const rotation = /\brotation\s+([0-3])\b/.exec(info!);
      if (!size || !rotation) continue;
      const width = Number(size[1]),
        height = Number(size[2]);
      if (width > 0 && height > 0 && width <= 16384 && height <= 16384)
        return { width, height, rotation: Number(rotation[1]) };
    }
  }
  throw new HearthRuntimeError(
    'device_not_ready',
    'The current Android display geometry is unavailable.',
  );
}

function sameDisplay(a: AndroidDisplay, b: AndroidDisplay): boolean {
  return a.width === b.width && a.height === b.height && a.rotation === b.rotation;
}

/** Build SDK candidates using the host's path syntax, including Windows executable suffixes. */
export function androidToolCandidates(
  platform: NodeJS.Platform = process.platform,
  env: NodeJS.ProcessEnv = process.env,
  home = homedir(),
): { adb: string[]; emulator: string[] } {
  const paths = platform === 'win32' ? win32 : posix;
  const defaultRoot =
    platform === 'win32'
      ? paths.join(env.LOCALAPPDATA ?? paths.join(home, 'AppData', 'Local'), 'Android', 'Sdk')
      : platform === 'darwin'
        ? paths.join(home, 'Library', 'Android', 'sdk')
        : paths.join(home, 'Android', 'Sdk');
  const roots = [env.ANDROID_HOME, env.ANDROID_SDK_ROOT, defaultRoot].filter(
    (value): value is string => !!value,
  );
  const search = (env.PATH ?? '').split(paths.delimiter).filter(Boolean);
  const suffix = platform === 'win32' ? '.exe' : '';
  return {
    adb: [
      ...roots.map((root) => paths.join(root, 'platform-tools', `adb${suffix}`)),
      ...search.map((root) => paths.join(root, `adb${suffix}`)),
    ],
    emulator: [
      ...roots.map((root) => paths.join(root, 'emulator', `emulator${suffix}`)),
      ...search.map((root) => paths.join(root, `emulator${suffix}`)),
    ],
  };
}

/** Serial addresses are deliberately never used as durable device identities. */
export class AndroidSimulatorDriver implements SimulatorDriver {
  private readonly commands = new SimulatorCommands();
  private adb?: string;
  private emulator?: string;
  private readonly hashes = new Map<string, { fingerprint: string; hash: string }>();
  private readonly previewDisplays = new Map<string, AndroidDisplay>();
  private readonly contacts = new Map<string, { transport: string; x: number; y: number }>();

  private async display(transport: string): Promise<AndroidDisplay> {
    return androidDisplayGeometry(
      (
        await this.commands.run(this.adb!, ['-t', transport, 'shell', 'dumpsys', 'display'])
      ).toString(),
    );
  }

  private async executable(candidates: string[]): Promise<string> {
    for (const candidate of candidates) {
      try {
        const resolved = await realpath(candidate);
        const metadata = await stat(resolved);
        if (!metadata.isFile()) continue;
        await access(resolved, constants.X_OK);
        const fingerprint = [
          metadata.dev,
          metadata.ino,
          metadata.size,
          metadata.mtimeMs,
          metadata.ctimeMs,
        ].join(':');
        const previous = this.hashes.get(resolved);
        if (previous?.fingerprint === fingerprint) return resolved;
        const hash = createHash('sha256')
          .update(await readFile(resolved))
          .digest('hex');
        if (previous && previous.hash !== hash)
          throw new HearthRuntimeError(
            'toolchain_changed',
            'Android tools changed. Restart Hearth after verifying the SDK installation.',
          );
        this.hashes.set(resolved, { fingerprint, hash });
        return resolved;
      } catch (error) {
        if (error instanceof HearthRuntimeError) throw error;
      }
    }
    throw new HearthRuntimeError(
      'setup_required',
      'Install Android SDK platform-tools and emulator, then configure an AVD.',
    );
  }

  async discover(): Promise<{ environment: SimulatorEnvironment; devices: SimulatorDevice[] }> {
    try {
      const candidates = androidToolCandidates();
      this.adb = await this.executable(candidates.adb);
      this.emulator = await this.executable(candidates.emulator);
      const names = (await this.commands.run(this.emulator, ['-list-avds']))
        .toString()
        .split(/\r?\n/)
        .map((line) => line.trim())
        .filter((line) => /^[\w.-]+$/.test(line));
      const devices: SimulatorDevice[] = [...new Set(names)].map((name) => ({
        id: `local:android:${name}`,
        platform: 'android',
        nativeId: name,
        name,
        osVersion: '',
        state: 'stopped',
        capabilities: ['screenshot', 'video', 'text', 'home', 'back', 'recents', 'lock', 'volume'],
      }));
      await Promise.all(
        devices.map(async (device) => {
          try {
            const avdRoot =
              process.env.ANDROID_AVD_HOME ??
              join(process.env.ANDROID_USER_HOME ?? join(homedir(), '.android'), 'avd');
            const ini = await readFile(join(avdRoot, `${device.nativeId}.ini`), 'utf8');
            const directory = /^path=(.+)$/m.exec(ini)?.[1]?.trim();
            if (!directory) return;
            const config = await readFile(join(directory, 'config.ini'), 'utf8');
            const values = new Map(
              config.split(/\r?\n/).map((line) => line.split('=').map((value) => value.trim())) as [
                string,
                string,
              ][],
            );
            device.hardwareProfileId = values.get('hw.device.name');
            device.deviceFamily = values.get('hw.device.name')?.toLowerCase().includes('tablet')
              ? 'tablet'
              : 'phone';
            const width = Number(values.get('hw.lcd.width')),
              height = Number(values.get('hw.lcd.height')),
              dpi = Number(values.get('hw.lcd.density'));
            if ([width, height, dpi].every((value) => Number.isFinite(value) && value > 0))
              device.screenMillimeters = {
                width: (width / dpi) * 25.4,
                height: (height / dpi) * 25.4,
              };
          } catch {
            /* Physical size is unavailable when the AVD hardware profile cannot be read. */
          }
        }),
      );
      const transports = (await this.commands.run(this.adb, ['devices', '-l'])).toString();
      const seen = new Set<string>();
      for (const line of transports.split(/\r?\n/)) {
        const match = /^(emulator-\d+)\s+device\s+.*\btransport_id:(\d+)/.exec(line);
        if (!match) continue;
        const serial = match[1]!,
          transport = match[2]!;
        try {
          const qemu = (
            await this.commands.run(this.adb, [
              '-t',
              transport,
              'shell',
              'getprop',
              'ro.kernel.qemu',
            ])
          )
            .toString()
            .trim();
          const bootQemu =
            qemu === '1'
              ? '1'
              : (
                  await this.commands.run(this.adb, [
                    '-t',
                    transport,
                    'shell',
                    'getprop',
                    'ro.boot.qemu',
                  ])
                )
                  .toString()
                  .trim();
          if (bootQemu !== '1') continue;
          const name = (await this.commands.run(this.adb, ['-t', transport, 'emu', 'avd', 'name']))
            .toString()
            .split(/\r?\n/)[0]!
            .trim();
          const device = devices.find((item) => item.nativeId === name);
          if (!device) continue;
          if (seen.has(name)) {
            device.state = 'unavailable';
            device.reason = 'Multiple transports claim this AVD.';
            delete device.transportId;
            continue;
          }
          seen.add(name);
          device.transportId = `${serial}:${transport}`;
          device.osVersion = (
            await this.commands.run(this.adb, [
              '-t',
              transport,
              'shell',
              'getprop',
              'ro.build.version.release',
            ])
          )
            .toString()
            .trim();
          const api = Number(
            (
              await this.commands.run(this.adb, [
                '-t',
                transport,
                'shell',
                'getprop',
                'ro.build.version.sdk',
              ])
            )
              .toString()
              .trim(),
          );
          if (api >= 29) device.capabilities.push('touch');
          device.state =
            (
              await this.commands.run(this.adb, [
                '-t',
                transport,
                'shell',
                'getprop',
                'sys.boot_completed',
              ])
            )
              .toString()
              .trim() === '1'
              ? 'running'
              : 'booting';
        } catch {
          /* An unverified or disappearing transport is never actionable. */
        }
      }
      return {
        environment: {
          platform: 'android',
          available: true,
          toolchain: this.adb,
          issues: devices.length ? [] : ['Create an Android Virtual Device in Android Studio.'],
        },
        devices,
      };
    } catch (error) {
      return {
        environment: {
          platform: 'android',
          available: false,
          issues: [error instanceof Error ? error.message : 'Android SDK is unavailable.'],
        },
        devices: [],
      };
    }
  }

  private async target(device: SimulatorDevice): Promise<string> {
    const match = /^emulator-\d+:(\d+)$/.exec(device.transportId ?? '');
    if (!this.adb || !match || device.state !== 'running')
      throw new HearthRuntimeError('device_gone', 'Reconnect the emulator first.');
    // Revalidate this transport only. Tool bytes are rehashed only after file identity changes.
    const adb = await this.executable([this.adb]);
    const transport = match[1]!;
    const name = (await this.commands.run(adb, ['-t', transport, 'emu', 'avd', 'name']))
      .toString()
      .split(/\r?\n/)[0]!
      .trim();
    const properties = (
      await this.commands.run(adb, ['-t', transport, 'shell', 'getprop'])
    ).toString();
    const qemu = /\[(?:ro.kernel.qemu|ro.boot.qemu)\]: \[1\]/.test(properties);
    const booted = /\[sys.boot_completed\]: \[1\]/.test(properties);
    if (name !== device.nativeId || !qemu || !booted)
      throw new HearthRuntimeError(
        'device_gone',
        'The emulator transport changed. Reconnect the device.',
      );
    return transport;
  }

  async boot(device: SimulatorDevice): Promise<void> {
    const found = (await this.discover()).devices.find((item) => item.id === device.id);
    if (!found || found.state !== 'stopped' || !this.emulator)
      throw new HearthRuntimeError('device_gone', 'The AVD is no longer available to boot.');
    const child = this.commands.spawn(this.emulator, ['-avd', device.nativeId, '-no-window']);
    child.stdout?.resume();
    child.stderr?.resume();
    let failure: Error | undefined;
    child.once('error', (error) => {
      failure = error;
    });
    const deadline = Date.now() + 180_000;
    while (Date.now() < deadline) {
      if (failure || child.exitCode !== null)
        throw new HearthRuntimeError(
          'boot_failed',
          failure?.message ?? 'The emulator exited before boot completed.',
        );
      const running = (await this.discover()).devices.find((item) => item.id === device.id);
      if (running?.state === 'running') return;
      await new Promise((resolve) => setTimeout(resolve, 1000));
    }
    throw new HearthRuntimeError(
      'outcome_unknown',
      'The emulator is still starting. Recheck its state before retrying.',
    );
  }
  async shutdown(device: SimulatorDevice): Promise<void> {
    const target = await this.target(device);
    await this.commands.run(this.adb!, ['-t', target, 'emu', 'kill'], { mutation: true });
  }
  async screenshot(device: SimulatorDevice): Promise<Buffer> {
    const target = await this.target(device);
    return this.commands.run(this.adb!, ['-t', target, 'exec-out', 'screencap', '-p'], {
      maxBytes: 32 * 1024 * 1024,
    });
  }
  async input(
    device: SimulatorDevice,
    action: SimulatorAction,
  ): Promise<{ accepted?: number; dropped?: number }> {
    const target = await this.target(device);
    const run = (args: string[]) =>
      this.commands.run(this.adb!, ['-t', target, 'shell', 'input', ...args], { mutation: true });
    const release = async () => {
      const contact = this.contacts.get(device.id);
      if (contact?.transport === target)
        await run(['motionevent', 'UP', String(contact.x), String(contact.y)]);
      if (this.contacts.get(device.id) === contact) this.contacts.delete(device.id);
    };
    if (action.kind === 'button') {
      const codes = {
        home: '3',
        back: '4',
        recents: '187',
        lock: '26',
        volumeUp: '24',
        volumeDown: '25',
      };
      await run([
        'keyevent',
        ...(action.press === 'long' ? ['--longpress'] : []),
        codes[action.button],
      ]);
      return {};
    }
    if (action.kind === 'key') {
      const codes = {
        Enter: '66',
        Backspace: '67',
        Tab: '61',
        Escape: '111',
        ArrowUp: '19',
        ArrowDown: '20',
        ArrowLeft: '21',
        ArrowRight: '22',
      };
      await run(['keyevent', codes[action.key]]);
      return {};
    }
    if (action.kind === 'text') {
      const characters = [...action.text];
      const safe = characters
        .filter((character) => /^[a-zA-Z0-9 .,!?_@+-]$/.test(character))
        .join('');
      if (safe) await run(['text', safe.replaceAll(' ', '%s')]);
      return { accepted: safe.length, dropped: characters.length - safe.length };
    }
    if (action.kind === 'touch') {
      if (!device.capabilities.includes('touch'))
        throw new HearthRuntimeError(
          'unsupported_capability',
          'Continuous input requires Android API 29 or newer.',
        );
      const display = await this.display(target);
      const preview = this.previewDisplays.get(device.id);
      if (
        (preview && !sameDisplay(preview, display)) ||
        Math.abs(action.width / action.height - display.width / display.height) > 0.01
      ) {
        await release();
        throw new HearthRuntimeError(
          'device_not_ready',
          'Wait for the rotated device preview before interacting.',
        );
      }
      const { width, height } = display;
      const x = Math.min(width - 1, Math.round((action.x * width) / action.width));
      const y = Math.min(height - 1, Math.round((action.y * height) / action.height));
      // Retain the last contact until UP is acknowledged so teardown can retry
      // an unsuccessful release without replaying the rest of the gesture.
      const contact = { transport: target, x, y };
      this.contacts.set(device.id, contact);
      await run(['motionevent', action.phase.toUpperCase(), String(x), String(y)]);
      if (action.phase === 'up' && this.contacts.get(device.id) === contact)
        this.contacts.delete(device.id);
      return {};
    }
    if (action.kind === 'release') {
      await release();
      return {};
    }
    throw new HearthRuntimeError('unsupported_capability', 'Android rotation is not available.');
  }
  close(): Promise<void> {
    return this.commands.close();
  }

  async stream(
    device: SimulatorDevice,
    frame: (frame: SimulatorVideoFrame) => void,
    failed: (error: Error) => void,
  ): Promise<() => Promise<void>> {
    const transport = await this.target(device);
    let display = await this.display(transport);
    let closed = false,
      child: ChildProcess | undefined,
      retries = 0;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let watch: ReturnType<typeof setInterval> | undefined;
    let checking = false;
    let restartForDisplay: (() => void) | undefined;
    let publishedDisplay: AndroidDisplay | undefined;
    const stop = async () => {
      closed = true;
      clearTimeout(timer);
      clearInterval(watch);
      if (this.previewDisplays.get(device.id) === publishedDisplay)
        this.previewDisplays.delete(device.id);
      if (child) await this.commands.processes.stop(child);
    };
    const fail = (error: Error) => {
      if (!closed) {
        failed(error);
        void stop();
      }
    };
    const start = () => {
      if (closed) return;
      const segmentDisplay = display;
      const { width, height } = segmentDisplay;
      const scale = Math.min(1, 1440 / Math.max(width, height));
      const encoded = `${Math.max(2, Math.floor((width * scale) / 2) * 2)}x${Math.max(2, Math.floor((height * scale) / 2) * 2)}`;
      let useful = false;
      let restarting = false;
      const parser = new H264AccessUnits((data) => {
        useful = true;
        retries = 0;
        publishedDisplay = segmentDisplay;
        this.previewDisplays.set(device.id, publishedDisplay);
        frame({ data, timestamp: Math.round(performance.now() * 1000) });
      });
      child = this.commands.spawn(this.adb!, [
        '-t',
        transport,
        'exec-out',
        'screenrecord',
        '--output-format=h264',
        '--time-limit=180',
        '--bit-rate=4000000',
        `--size=${encoded}`,
        '-',
      ]);
      const current = child;
      restartForDisplay = () => {
        restarting = true;
        clearTimeout(timer);
      };
      timer = setTimeout(() => {
        if (!useful)
          fail(
            new HearthRuntimeError(
              'stream_failed',
              'The Android recorder did not produce a frame.',
            ),
          );
      }, 30_000);
      current.stdout?.on('data', (data: Buffer) => {
        if (!closed && !restarting)
          try {
            parser.push(data);
          } catch (error) {
            fail(error as Error);
          }
      });
      current.stderr?.resume();
      current.once('error', (error) => {
        if (!restarting) fail(error);
      });
      current.once('close', (code) => {
        if (closed || restarting) return;
        clearTimeout(timer);
        child = undefined;
        restartForDisplay = undefined;
        try {
          parser.finish();
        } catch (error) {
          fail(error as Error);
          return;
        }
        if (code !== 0 || !useful) retries++;
        if (retries >= 3) {
          fail(
            new HearthRuntimeError(
              'stream_failed',
              'The Android recorder repeatedly stopped. Reconnect to retry.',
            ),
          );
          return;
        }
        timer = setTimeout(
          () => {
            void (async () => {
              await this.target(device);
              display = await this.display(transport);
              start();
            })().catch(fail);
          },
          useful ? 100 : 1000 * retries,
        );
      });
    };
    start();
    // screenrecord keeps its encoder dimensions for the whole segment. Recreate it
    // after a display change so the canvas never becomes a letterboxed input space.
    watch = setInterval(() => {
      if (closed || checking || !child) return;
      checking = true;
      const current = child;
      void (async () => {
        const next = await this.display(transport);
        if (closed || child !== current || sameDisplay(display, next)) return;
        restartForDisplay?.();
        await this.commands.processes.stop(current);
        if (closed) return;
        display = next;
        start();
      })()
        .catch(fail)
        .finally(() => {
          checking = false;
        });
    }, 1000);
    watch.unref?.();
    return stop;
  }
}
