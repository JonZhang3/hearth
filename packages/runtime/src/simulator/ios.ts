import { access } from 'node:fs/promises';
import { constants } from 'node:fs';
import type { SimulatorAction, SimulatorDevice, SimulatorEnvironment } from '@hearth/contracts';
import { z } from 'zod';
import { HearthRuntimeError } from '../errors.ts';
import { SimulatorCommands } from './command.ts';
import type { SimulatorDriver } from './driver.ts';
import { SimulatorNativeClient, type SimulatorVideoFrame } from './native-client.ts';

const Listing = z.object({
  devices: z.record(
    z.string(),
    z.array(
      z.object({
        udid: z.string().uuid(),
        name: z.string(),
        state: z.string(),
        isAvailable: z.boolean(),
        deviceTypeIdentifier: z.string().optional(),
        availabilityError: z.string().optional(),
      }),
    ),
  ),
});

export class IOSSimulatorDriver implements SimulatorDriver {
  private readonly commands = new SimulatorCommands();
  private developerDirectory?: string;
  private native?: SimulatorNativeClient;
  private screenCorners = new Map<string, number>();
  private physicalSizes = new Map<string, SimulatorDevice['screenMillimeters']>();

  async discover(): Promise<{ environment: SimulatorEnvironment; devices: SimulatorDevice[] }> {
    if (process.platform !== 'darwin')
      return {
        environment: {
          platform: 'ios',
          available: false,
          issues: ['iOS Simulator requires macOS and Xcode.'],
        },
        devices: [],
      };
    try {
      const directory = (await this.commands.run('/usr/bin/xcode-select', ['-p']))
        .toString()
        .trim();
      await access(`${directory}/Platforms/iPhoneSimulator.platform`, constants.R_OK);
      if (this.developerDirectory && this.developerDirectory !== directory) {
        await this.native?.close();
        this.native = undefined;
        this.physicalSizes.clear();
        this.screenCorners.clear();
      }
      this.developerDirectory = directory;
      let helper = false;
      if (process.env.HEARTH_SIMULATOR_HELPER) {
        try {
          await access(process.env.HEARTH_SIMULATOR_HELPER, constants.X_OK);
          this.native ??= new SimulatorNativeClient(process.env.HEARTH_SIMULATOR_HELPER, {
            ...process.env,
            DEVELOPER_DIR: directory,
          });
          await this.native.start();
          helper = true;
        } catch {
          /* Discovery remains available when the native backend cannot run. */
        }
      }
      const listing = Listing.parse(
        JSON.parse((await this.run(['list', 'devices', '--json'])).toString()),
      );
      const types = z
        .object({
          devicetypes: z.array(z.object({ identifier: z.string(), bundlePath: z.string() })),
        })
        .parse(
          JSON.parse((await this.run(['list', 'devicetypes', '--json'])).toString()),
        ).devicetypes;
      const sizes = this.physicalSizes;
      const usedTypes = new Set(
        Object.values(listing.devices)
          .flat()
          .map((entry) => entry.deviceTypeIdentifier),
      );
      await Promise.all(
        types
          .filter((type) => usedTypes.has(type.identifier) && !sizes.has(type.identifier))
          .map(async (type) => {
            sizes.set(type.identifier, undefined);
            try {
              const raw = JSON.parse(
                (
                  await this.commands.run('/usr/bin/plutil', [
                    '-extract',
                    'capabilities.displays',
                    'json',
                    '-o',
                    '-',
                    `${type.bundlePath}/Contents/Resources/capabilities.plist`,
                  ])
                ).toString(),
              );
              const displays = z
                .array(
                  z.object({
                    deviceName: z.string().optional(),
                    width: z.number().positive(),
                    height: z.number().positive(),
                    hdpi: z.number().positive(),
                    vdpi: z.number().positive(),
                    cornerRadiusUL: z.number().nonnegative().optional(),
                    scale: z.number().positive().optional(),
                  }),
                )
                .parse(raw);
              const display = displays.find((item) => item.deviceName === 'primary');
              if (display?.cornerRadiusUL != null && display.scale)
                this.screenCorners.set(
                  type.identifier,
                  (display.cornerRadiusUL * display.scale) / display.width,
                );
              if (display)
                sizes.set(type.identifier, {
                  width: (display.width / display.hdpi) * 25.4,
                  height: (display.height / display.vdpi) * 25.4,
                });
            } catch {
              /* Missing physical metadata must not prevent device discovery. */
            }
          }),
      );
      const devices: SimulatorDevice[] = [];
      for (const [runtime, entries] of Object.entries(listing.devices)) {
        if (!runtime.includes('.iOS-')) continue;
        for (const entry of entries)
          devices.push({
            id: `local:ios:${entry.udid}`,
            platform: 'ios',
            nativeId: entry.udid,
            name: entry.name,
            hardwareProfileId: entry.deviceTypeIdentifier,
            screenCornerRadiusRatio: this.screenCorners.get(entry.deviceTypeIdentifier ?? ''),
            deviceFamily: entry.deviceTypeIdentifier?.includes('iPad') ? 'tablet' : 'phone',
            screenMillimeters: sizes.get(entry.deviceTypeIdentifier ?? ''),
            osVersion: runtime.split('.iOS-')[1]!.replaceAll('-', '.'),
            state: !entry.isAvailable
              ? 'unavailable'
              : entry.state === 'Booted'
                ? 'running'
                : entry.state === 'Shutdown'
                  ? 'stopped'
                  : 'booting',
            ...(entry.availabilityError ? { reason: entry.availabilityError } : {}),
            capabilities: [
              'screenshot',
              ...(helper ? (['touch', 'text', 'home', 'lock', 'volume', 'video'] as const) : []),
            ],
          });
      }
      return {
        environment: {
          platform: 'ios',
          available: true,
          toolchain: directory,
          issues: helper
            ? []
            : ['Build or install the native helper to enable live display and touch input.'],
        },
        devices,
      };
    } catch (error) {
      return {
        environment: {
          platform: 'ios',
          available: false,
          issues: [error instanceof Error ? error.message : 'Xcode is unavailable.'],
        },
        devices: [],
      };
    }
  }

  private run(
    args: string[],
    mutation = false,
    timeout = 10_000,
    maxBytes?: number,
  ): Promise<Buffer> {
    if (!this.developerDirectory)
      throw new HearthRuntimeError('setup_required', 'Recheck Xcode before operating a simulator.');
    return this.commands.run('/usr/bin/xcrun', ['simctl', ...args], {
      mutation,
      timeout,
      maxBytes,
      env: { ...process.env, DEVELOPER_DIR: this.developerDirectory },
    });
  }

  async boot(device: SimulatorDevice): Promise<void> {
    await this.run(['boot', device.nativeId], true, 30_000);
    await this.run(['bootstatus', device.nativeId, '-b'], false, 180_000);
  }
  async shutdown(device: SimulatorDevice): Promise<void> {
    const isStopped = async () => {
      const listing = Listing.parse(
        JSON.parse((await this.run(['list', 'devices', '--json'])).toString()),
      );
      return Object.values(listing.devices)
        .flat()
        .some((entry) => entry.udid === device.nativeId && entry.state === 'Shutdown');
    };
    if (await isStopped()) return;
    try {
      await this.run(['shutdown', device.nativeId], true, 30_000);
    } catch (error) {
      // A concurrent external shutdown is success only when a fresh query confirms it.
      if (await isStopped().catch(() => false)) return;
      throw error;
    }
  }
  screenshot(device: SimulatorDevice): Promise<Buffer> {
    return this.run(
      ['io', device.nativeId, 'screenshot', '--type=png', '-'],
      false,
      10_000,
      32 * 1024 * 1024,
    );
  }
  async input(
    device: SimulatorDevice,
    action: SimulatorAction,
  ): Promise<{ accepted?: number; dropped?: number }> {
    if (!this.native)
      throw new HearthRuntimeError(
        'unsupported_capability',
        'The native input helper is unavailable.',
      );
    if (action.kind === 'rotate')
      throw new HearthRuntimeError(
        'unsupported_capability',
        'This helper does not support this operation.',
      );
    const { kind, ...args } = action;
    const result = await this.native.request(kind, { udid: device.nativeId, ...args });
    return z
      .object({
        accepted: z.number().int().nonnegative().optional(),
        dropped: z.number().int().nonnegative().optional(),
      })
      .parse(result);
  }
  async stream(
    device: SimulatorDevice,
    frame: (frame: SimulatorVideoFrame) => void,
    failed: (error: Error) => void,
  ): Promise<() => Promise<void>> {
    if (!this.native)
      throw new HearthRuntimeError(
        'unsupported_capability',
        'The native video helper is unavailable.',
      );
    return this.native.stream(device.nativeId, frame, failed);
  }
  async close(): Promise<void> {
    await this.native?.close();
    await this.commands.close();
  }
}
