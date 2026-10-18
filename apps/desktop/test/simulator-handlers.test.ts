import { expect, mock, test } from 'bun:test';
import { EventEmitter } from 'node:events';

// Electron module mocks are process-global in Bun; isolate this broker test from other native tests.
if (process.env.HEARTH_SIMULATOR_BROKER_TEST !== '1') {
  test('simulator broker regression in an isolated Electron mock process', async () => {
    const child = Bun.spawn([process.execPath, 'test', import.meta.path], {
      env: { ...process.env, HEARTH_SIMULATOR_BROKER_TEST: '1' },
      stdout: 'pipe',
      stderr: 'pipe',
    });
    const [code, stderr] = await Promise.all([child.exited, new Response(child.stderr).text()]);
    expect(code, stderr).toBe(0);
  });
} else {
  const handlers = new Map<string, (...args: any[]) => any>();
  const channels: Array<{ port1: Port; port2: Port }> = [];
  class Port extends EventEmitter {
    closed = false;
    messages: unknown[] = [];
    start() {}
    postMessage(message: unknown) {
      this.messages.push(message);
    }
    close() {
      if (!this.closed) {
        this.closed = true;
        this.emit('close');
      }
    }
  }
  mock.module('electron', () => ({
    ipcMain: { handle: (name: string, fn: (...args: any[]) => any) => handlers.set(name, fn) },
    screen: new EventEmitter(),
    BrowserWindow: {},
    dialog: {},
    MessageChannelMain: class {
      port1 = new Port();
      port2 = new Port();
      constructor() {
        channels.push(this);
      }
    },
  }));
  const { registerSimulatorHandlers } = await import('../src/main/simulator-handlers');

  test('visible panel subscriptions coexist and teardown affects only the requested token', async () => {
    registerSimulatorHandlers(
      () => {},
      async () => ({}) as any,
      () => {},
    );
    const sender = Object.assign(new EventEmitter(), { id: 1 });
    const event = { sender, senderFrame: { postMessage() {} } };
    const first = crypto.randomUUID(),
      second = crypto.randomUUID();
    const target = { threadId: 'thread-a', deviceId: 'device-a', generation: 1 };
    const open = handlers.get('hearth:simulator:stream')!;
    await open(event, { token: first, target });
    await open(event, {
      token: second,
      target: { ...target, threadId: 'thread-b', deviceId: 'device-b' },
    });
    expect(channels.every((channel) => !channel.port1.closed)).toBe(true);
    handlers.get('hearth:simulator:close-stream')!(event, first);
    expect(channels[0]!.port1.closed).toBe(true);
    expect(channels[2]!.port1.closed).toBe(false);
    sender.emit('destroyed');
    expect(channels.every((channel) => channel.port1.closed)).toBe(true);
  });
}
