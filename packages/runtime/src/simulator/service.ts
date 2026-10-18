import { randomUUID } from 'node:crypto';
import { z } from 'zod';
import {
  SimulatorAttachmentSchema,
  SimulatorPreferencesSchema,
  ThreadIdSchema,
  type SimulatorDevice,
  type SimulatorEnvironment,
  type SimulatorAttachment,
  type SimulatorPreferences,
  type SimulatorSnapshot,
  type SimulatorTarget,
  type SimulatorAction,
  type SimulatorImage,
  type ThreadId,
} from '@hearth/contracts';
import { simulatorAttachConflict } from '@hearth/core';
import type { RuntimeStorage } from '../storage.ts';
import { assertLocalWorkspace } from '../workspace-execution.ts';
import { HearthRuntimeError } from '../errors.ts';
import { KeyedOperationQueue } from '../keyed-operation-queue.ts';
import { IOSSimulatorDriver } from './ios.ts';
import { AndroidSimulatorDriver } from './android.ts';
import type { SimulatorDriver } from './driver.ts';
import { pngDimensions } from './command.ts';
import type { SimulatorVideoFrame } from './native-client.ts';

const SavedState = z.object({
  attachments: z.array(SimulatorAttachmentSchema).max(4),
  preferences: SimulatorPreferencesSchema,
});

/** Thread-owned local devices. Provider tools must pass through a separate consent boundary. */
export class SimulatorService {
  private readonly attachments = new Map<string, SimulatorAttachment>();
  private readonly preferences = new Map<ThreadId, SimulatorPreferences>();
  private readonly operations = new KeyedOperationQueue<string>();
  private devices: SimulatorDevice[] = [];
  private environments: SimulatorEnvironment[] = [];
  private discovering?: Promise<void>;
  private lastDiscovery = 0;
  private closing = false;
  private monitor?: ReturnType<typeof setInterval>;
  private monitoring = false;
  private readonly streams = new Map<string, () => Promise<void>>();

  constructor(
    private readonly storage: RuntimeStorage,
    private readonly drivers: Record<'ios' | 'android', SimulatorDriver> = {
      ios: new IOSSimulatorDriver(),
      android: new AndroidSimulatorDriver(),
    },
    private readonly changed: (threadId: ThreadId) => void = () => {},
  ) {
    for (const row of storage.listSimulatorStates()) {
      const parsed = SavedState.safeParse(row.state);
      if (!parsed.success) continue;
      const threadId = ThreadIdSchema.parse(row.threadId);
      if (!storage.getChatThread(threadId) || storage.getChatThread(threadId)?.archivedAt) continue;
      this.preferences.set(threadId, parsed.data.preferences);
      for (const item of parsed.data.attachments) {
        if (
          item.threadId !== threadId ||
          simulatorAttachConflict([...this.attachments.values()], threadId, item.deviceId)
        )
          continue;
        this.attachments.set(item.id, {
          ...item,
          state: 'reconnectable',
          generation: this.nextGeneration(item.deviceId, item.generation),
        });
      }
    }
  }

  private nextGeneration(deviceId: string, previous = 0): number {
    return this.storage.nextSimulatorGeneration(deviceId, previous);
  }

  private startMonitor(): void {
    if (this.monitor || this.closing) return;
    this.monitor = setInterval(() => {
      if (this.monitoring || this.closing || !this.attachments.size) return;
      this.monitoring = true;
      void (async () => {
        const before = JSON.stringify(this.devices);
        await this.discover(true);
        if (this.closing) return;
        await this.reconcile();
        if (before !== JSON.stringify(this.devices))
          for (const threadId of new Set(
            [...this.attachments.values()].map((item) => item.threadId),
          ))
            this.changed(threadId);
      })()
        .catch(() => undefined)
        .finally(() => {
          this.monitoring = false;
        });
    }, 3000);
    this.monitor.unref?.();
  }

  /** Invalidate the generation before teardown so stale input and frames cannot survive a disconnect. */
  private async disconnect(attachment: SimulatorAttachment): Promise<void> {
    if (this.attachments.get(attachment.id) !== attachment || attachment.state !== 'attached')
      return;
    attachment.state = 'reconnectable';
    attachment.generation = this.nextGeneration(attachment.deviceId, attachment.generation);
    await this.releaseAttachment(attachment);
    this.persist(attachment.threadId);
    this.changed(attachment.threadId);
  }

  private async reconcile(): Promise<void> {
    await Promise.all(
      [...this.attachments.values()].map((attachment) =>
        this.operations.enqueue(attachment.deviceId, async () => {
          if (this.closing || this.attachments.get(attachment.id) !== attachment) return;
          const owner = this.storage.getChatThread(attachment.threadId);
          if (!owner || owner.archivedAt) {
            await this.releaseAttachment(attachment);
            this.attachments.delete(attachment.id);
            if (owner) this.persist(attachment.threadId);
            this.changed(attachment.threadId);
            return;
          }
          const device = this.devices.find((item) => item.id === attachment.deviceId);
          if (!device || device.state !== 'running') await this.disconnect(attachment);
        }),
      ),
    );
  }

  private validate(threadId: ThreadId): void {
    if (this.closing)
      throw new HearthRuntimeError('runtime_closing', 'Device operations are stopping.');
    const thread = this.storage.getChatThread(threadId);
    if (!thread || thread.archivedAt)
      throw new HearthRuntimeError('thread_unavailable', 'The conversation is no longer active.');
    assertLocalWorkspace(this.storage, thread.workspaceId);
  }

  private async discover(force = false): Promise<void> {
    if (this.discovering) {
      await this.discovering;
      if (force) return this.discover(true);
      return;
    }
    if (!force && Date.now() - this.lastDiscovery < 3000) return;
    this.discovering = Promise.all([this.drivers.ios.discover(), this.drivers.android.discover()])
      .then((results) => {
        this.devices = results.flatMap((result) => result.devices);
        this.environments = results.map((result) => result.environment);
        this.lastDiscovery = Date.now();
      })
      .finally(() => {
        this.discovering = undefined;
      });
    return this.discovering;
  }

  private persist(threadId: ThreadId): void {
    this.storage.saveSimulatorState(threadId, {
      attachments: [...this.attachments.values()].filter((item) => item.threadId === threadId),
      preferences: this.preferences.get(threadId) ?? SimulatorPreferencesSchema.parse({}),
    });
  }

  async snapshot(threadId: ThreadId): Promise<SimulatorSnapshot> {
    this.validate(threadId);
    await this.discover();
    await this.reconcile();
    this.startMonitor();
    return this.snapshotData(threadId);
  }

  private snapshotData(threadId: ThreadId): SimulatorSnapshot {
    const attachments = [...this.attachments.values()];
    return {
      devices: this.devices,
      environments: this.environments,
      attachments: attachments.filter((item) => item.threadId === threadId),
      claims: attachments.map((item) => ({
        deviceId: item.deviceId,
        threadId: item.threadId,
      })),
      preferences: this.preferences.get(threadId) ?? SimulatorPreferencesSchema.parse({}),
    };
  }

  async updatePreferences(
    threadId: ThreadId,
    patch: Partial<SimulatorPreferences>,
  ): Promise<SimulatorSnapshot> {
    this.validate(threadId);
    this.preferences.set(
      threadId,
      SimulatorPreferencesSchema.parse({ ...this.preferences.get(threadId), ...patch }),
    );
    this.persist(threadId);
    return this.snapshotData(threadId);
  }

  async attach(threadId: ThreadId, deviceId: string, boot: boolean): Promise<SimulatorSnapshot> {
    await this.reconcile();
    // A service-wide attachment queue prevents simultaneous additions from exceeding the Thread limit.
    return this.operations.enqueue('attachments', () =>
      this.operations.enqueue(deviceId, async () => {
        this.validate(threadId);
        const conflict = simulatorAttachConflict(
          [...this.attachments.values()],
          threadId,
          deviceId,
        );
        if (conflict)
          throw new HearthRuntimeError(
            conflict,
            conflict === 'device_in_use'
              ? 'This device belongs to another conversation.'
              : 'Detach a device before attaching another.',
          );
        await this.discover(true);
        let device = this.devices.find((item) => item.id === deviceId);
        if (!device || device.state === 'unavailable')
          throw new HearthRuntimeError('device_gone', 'The device is unavailable.');
        if (device.state !== 'running') {
          if (!boot || device.state !== 'stopped')
            throw new HearthRuntimeError(
              'device_not_ready',
              'Start the device and wait for it to finish booting.',
            );
          await this.drivers[device.platform].boot(device);
          await this.discover(true);
          device = this.devices.find((item) => item.id === deviceId);
          if (!device || device.state !== 'running')
            throw new HearthRuntimeError(
              'device_not_ready',
              'The device has not finished starting.',
            );
        }
        this.validate(threadId);
        const existing = [...this.attachments.values()].find((item) => item.deviceId === deviceId);
        const attachment: SimulatorAttachment = {
          id: existing?.id ?? randomUUID(),
          threadId,
          deviceId,
          generation: this.nextGeneration(deviceId, existing?.generation),
          state: 'attached',
        };
        this.attachments.set(attachment.id, attachment);
        this.startMonitor();
        return this.updatePreferences(threadId, { selectedDeviceId: deviceId, open: true });
      }),
    );
  }

  private attachment(input: SimulatorTarget): SimulatorAttachment {
    this.validate(input.threadId);
    const attachment = [...this.attachments.values()].find(
      (item) => item.threadId === input.threadId && item.deviceId === input.deviceId,
    );
    if (!attachment || attachment.generation !== input.generation)
      throw new HearthRuntimeError('stale_attachment', 'The device attachment changed.');
    return attachment;
  }

  private target(input: SimulatorTarget): {
    attachment: SimulatorAttachment;
    device: SimulatorDevice;
    driver: SimulatorDriver;
  } {
    const attachment = this.attachment(input);
    const device = this.devices.find((item) => item.id === input.deviceId);
    if (!device) throw new HearthRuntimeError('device_gone', 'The device is unavailable.');
    return { attachment, device, driver: this.drivers[device.platform] };
  }

  async detach(input: SimulatorTarget, shutdown = false): Promise<SimulatorSnapshot> {
    return this.operations.enqueue('attachments', () =>
      this.operations.enqueue(input.deviceId, async () => {
        const attachment = this.attachment(input);
        const device = this.devices.find((item) => item.id === input.deviceId);
        await this.releaseAttachment(attachment);
        if (shutdown && device) {
          const driver = this.drivers[device.platform];
          try {
            await driver.shutdown(device);
          } catch (error) {
            await this.discover(true);
            await this.disconnect(attachment);
            throw error;
          }
        }
        this.attachments.delete(attachment.id);
        const next = [...this.attachments.values()].find(
          (item) => item.threadId === input.threadId,
        );
        this.lastDiscovery = 0;
        await this.discover(true);
        return this.updatePreferences(input.threadId, { selectedDeviceId: next?.deviceId ?? null });
      }),
    );
  }

  async screenshot(input: SimulatorTarget): Promise<SimulatorImage> {
    return this.operations.enqueue(input.deviceId, async () => {
      const { attachment, device, driver } = this.target(input);
      if (attachment.state !== 'attached' || device.state !== 'running')
        throw new HearthRuntimeError('device_not_ready', 'Reconnect the device first.');
      const png = await driver.screenshot(device);
      this.target(input);
      return {
        mimeType: 'image/png',
        base64: png.toString('base64'),
        ...pngDimensions(png),
        coordinateSpace: 'screenshot_pixels',
        generation: input.generation,
      };
    });
  }

  async input(
    input: SimulatorTarget,
    action: SimulatorAction,
  ): Promise<{ accepted?: number; dropped?: number }> {
    return this.operations.enqueue(input.deviceId, async () => {
      const { attachment, device, driver } = this.target(input);
      if (attachment.state !== 'attached' || device.state !== 'running')
        throw new HearthRuntimeError('device_not_ready', 'Reconnect the device first.');
      if (action.kind === 'button') {
        const capability =
          action.button === 'volumeUp' || action.button === 'volumeDown' ? 'volume' : action.button;
        if (
          !device.capabilities.includes(capability) ||
          (action.press === 'long' &&
            !device.longPressButtons?.some((button) => button === action.button))
        )
          throw new HearthRuntimeError(
            'unsupported_capability',
            'This hardware button gesture is unavailable.',
          );
      }
      return driver.input(device, action);
    });
  }

  async close(): Promise<void> {
    this.closing = true;
    clearInterval(this.monitor);
    await Promise.allSettled(
      [...this.attachments.values()].map((attachment) =>
        this.operations.enqueue(attachment.deviceId, () => this.releaseAttachment(attachment)),
      ),
    );
    await Promise.allSettled(Object.values(this.drivers).map((driver) => driver.close()));
  }

  private async releaseAttachment(attachment: SimulatorAttachment): Promise<void> {
    await this.streams
      .get(attachment.id)?.()
      .catch(() => undefined);
    const device = this.devices.find((item) => item.id === attachment.deviceId);
    if (device?.capabilities.includes('touch')) {
      await this.drivers[device.platform].input(device, { kind: 'release' }).catch(() => undefined);
    }
  }

  async openStream(
    input: SimulatorTarget,
    frame: (frame: SimulatorVideoFrame) => void,
    failed: (error: Error) => void,
  ): Promise<() => Promise<void>> {
    return this.operations.enqueue(input.deviceId, async () => {
      const { attachment, device, driver } = this.target(input);
      if (
        attachment.state !== 'attached' ||
        device.state !== 'running' ||
        !driver.stream ||
        !device.capabilities.includes('video')
      )
        throw new HearthRuntimeError(
          'unsupported_capability',
          'Live display is unavailable for this device.',
        );
      await this.streams.get(attachment.id)?.();
      let stopped = false;
      let reported = false;
      const streamFailed = (error: Error) => {
        if (stopped || reported) return;
        reported = true;
        failed(error);
        void this.operations
          .enqueue(input.deviceId, async () => {
            if (this.closing || attachment.generation !== input.generation) return;
            await this.disconnect(attachment);
            this.lastDiscovery = 0;
          })
          .catch(() => undefined);
      };
      const close = await driver
        .stream(
          device,
          (value) => {
            try {
              this.target(input);
              frame(value);
            } catch (error) {
              streamFailed(error as Error);
            }
          },
          streamFailed,
        )
        .catch((error: unknown) => {
          streamFailed(error instanceof Error ? error : new Error(String(error)));
          throw error;
        });
      const stop = async () => {
        if (stopped) return;
        stopped = true;
        if (this.streams.get(attachment.id) === stop) this.streams.delete(attachment.id);
        await close();
      };
      try {
        this.target(input);
      } catch (error) {
        await stop();
        throw error;
      }
      this.streams.set(attachment.id, stop);
      // Port loss must release input even when the Renderer cannot run its cleanup.
      // Serialize with input and ignore late closes from a replaced subscription.
      return () =>
        this.operations.enqueue(input.deviceId, async () => {
          if (stopped) return;
          try {
            await stop();
          } finally {
            if (
              this.attachments.get(attachment.id) === attachment &&
              attachment.generation === input.generation &&
              device.capabilities.includes('touch')
            )
              await driver.input(device, { kind: 'release' });
          }
        });
    });
  }
}
