import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import path from 'node:path';
import {
  ipcMain,
  screen,
  BrowserWindow,
  dialog,
  MessageChannelMain,
  type MessagePortMain,
  type IpcMainInvokeEvent,
} from 'electron';
import { writeFile } from 'node:fs/promises';
import {
  RuntimeRequestSchema,
  SimulatorTargetSchema,
  SimulatorStreamRequestSchema,
} from '@hearth/contracts';
import type { RuntimeClient } from './runtime-client';

/** Only the trusted application document can request local device operations. */
export function registerSimulatorHandlers(
  assertTrusted: (event: IpcMainInvokeEvent) => void,
  runtime: () => Promise<RuntimeClient>,
  connect: (target: unknown, port: MessagePortMain) => void,
): void {
  const displayDensities = new Map<number, Promise<number | null>>();
  screen.on('display-metrics-changed', (_event, display) => displayDensities.delete(display.id));
  screen.on('display-removed', (_event, display) => displayDensities.delete(display.id));
  ipcMain.handle('hearth:simulator:display-metrics', async (event) => {
    assertTrusted(event);
    if (process.platform !== 'darwin') return null;
    const window = BrowserWindow.fromWebContents(event.sender);
    if (!window) return null;
    const display = screen.getDisplayMatching(window.getBounds());
    const helper = path.join(path.dirname(process.execPath), 'hearth-display-metrics');
    let pending = displayDensities.get(display.id);
    if (!pending) {
      pending = (async () => {
        try {
          const { stdout } = await promisify(execFile)(helper, [String(display.id)], {
            timeout: 3000,
            maxBuffer: 4096,
          });
          const metrics: unknown = JSON.parse(stdout);
          if (
            !metrics ||
            typeof metrics !== 'object' ||
            !('width' in metrics) ||
            !('pointsWidth' in metrics)
          )
            return null;
          const { width, pointsWidth } = metrics;
          if (
            typeof width !== 'number' ||
            typeof pointsWidth !== 'number' ||
            !Number.isFinite(width) ||
            !Number.isFinite(pointsWidth) ||
            width <= 0 ||
            pointsWidth <= 0
          )
            return null;
          return pointsWidth / width;
        } catch {
          return null;
        }
      })();
      displayDensities.set(display.id, pending);
    }
    const density = await pending;
    // CSS pixels differ from desktop points when application zoom is enabled.
    return density == null
      ? null
      : { cssPixelsPerMillimeter: density / event.sender.getZoomFactor() };
  });
  const connections = new Map<number, Map<string, () => void>>();
  ipcMain.handle('hearth:simulator:close-stream', (event, value: unknown) => {
    assertTrusted(event);
    connections
      .get(event.sender.id)
      ?.get(SimulatorStreamRequestSchema.shape.token.parse(value))?.();
  });
  ipcMain.handle('hearth:simulator:stream', async (event, value: unknown) => {
    assertTrusted(event);
    const input = SimulatorStreamRequestSchema.parse(value);
    const owner = event.sender.id;
    let entries = connections.get(owner);
    if (!entries) {
      entries = new Map();
      connections.set(owner, entries);
    }
    // Separate visible panels own independent subscriptions.
    entries.get(input.token)?.();
    connections.set(owner, entries);
    const { port1, port2 } = new MessageChannelMain();
    const { port1: renderer, port2: delivered } = new MessageChannelMain();
    let closed = false;
    const close = () => {
      if (closed) return;
      closed = true;
      port1.close();
      renderer.close();
      port2.close();
      delivered.close();
      entries.delete(input.token);
      if (!entries.size) connections.delete(owner);
      event.sender.removeListener('destroyed', close);
      event.sender.removeListener('did-start-navigation', close);
    };
    entries.set(input.token, close);
    event.sender.once('destroyed', close);
    event.sender.once('did-start-navigation', close);
    port1.on('message', (message) => {
      if (!closed) renderer.postMessage(message.data);
    });
    renderer.on('message', (message) => {
      if (message.data === 'close') close();
      else if (message.data === 'ack' && !closed) port1.postMessage('ack');
    });
    port1.on('close', close);
    renderer.on('close', close);
    port1.start();
    renderer.start();
    try {
      await runtime();
      if (closed) return;
      assertTrusted(event);
      connect(input.target, port2);
      event.senderFrame!.postMessage('hearth:simulator:port', input.token, [delivered]);
    } catch (error) {
      close();
      port2.close();
      delivered.close();
      throw error;
    }
  });
  for (const method of [
    'snapshot',
    'attach',
    'detach',
    'shutdown',
    'preferences',
    'screenshot',
    'input',
  ] as const) {
    ipcMain.handle(`hearth:simulator:${method}`, async (event, input: unknown) => {
      assertTrusted(event);
      const request = RuntimeRequestSchema.parse({
        kind: 'request',
        id: 'simulator-ui',
        method: `simulator.${method}`,
        params: input,
      });
      return (await runtime()).request(
        request.method,
        request.params,
        method === 'attach' ? 210_000 : 30_000,
      );
    });
  }
  ipcMain.handle('hearth:simulator:save-screenshot', async (event, input: unknown) => {
    assertTrusted(event);
    const target = SimulatorTargetSchema.parse(input);
    const image = await (await runtime()).request('simulator.screenshot', target);
    const destination = await dialog.showSaveDialog({
      title: 'Save device screenshot',
      defaultPath: `Screenshot-${new Date().toISOString().replaceAll(':', '-')}.png`,
      filters: [{ name: 'PNG image', extensions: ['png'] }],
    });
    if (destination.canceled || !destination.filePath) return false;
    await writeFile(destination.filePath, Buffer.from(image.base64, 'base64'));
    return true;
  });
}
