import { expect, test, spyOn } from 'bun:test';
import type { ChildProcess } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { SimulatorNativeClient } from './native-client';

test('Node writable pipe errors reject operations without crashing or poisoning a replacement helper', async () => {
  // Bun does not reproduce Node's callback-plus-error-event pipe behavior.
  const build = await Bun.build({
    entrypoints: [fileURLToPath(new URL('./native-client.ts', import.meta.url))],
    target: 'node',
    format: 'cjs',
  });
  expect(build.success).toBe(true);
  const script = `{
const assert = require('node:assert/strict');
const { EventEmitter } = require('node:events');
const { Writable, PassThrough } = require('node:stream');
const client = new module.exports.SimulatorNativeClient('mock-helper');
let failWrite = false, child, failures = 0;
client.commands.spawn = () => {
  const current = new EventEmitter();
  current.stdout = new PassThrough(); current.stderr = new PassThrough();
  current.stdin = new Writable({write(packet, _encoding, callback) {
    if (failWrite) { callback(Object.assign(new Error('broken pipe'), {code: 'EPIPE'})); return; }
    const request = JSON.parse(packet.subarray(5).toString());
    callback();
    queueMicrotask(() => {
      const payload = Buffer.from(JSON.stringify({requestId: request.requestId, result: request.operation === 'hello' ? {version: 1} : {}}));
      const header = Buffer.alloc(5); header.writeUInt32LE(payload.length); header[4] = 1;
      current.stdout.emit('data', Buffer.concat([header, payload]));
    });
  }});
  child = current; return current;
};
client.commands.processes.stop = async () => {};
(async () => {
  try {
    await client.stream('device', () => {}, () => failures++);
    const old = child;
    failWrite = true;
    await assert.rejects(client.request('button', {}), /native input connection closed/);
    await new Promise(resolve => setImmediate(resolve));
    assert.equal(client.child, undefined);
    assert.equal(client.pending.size, 0);
    assert.equal(failures, 1);
    failWrite = false;
    await client.start();
    assert.notEqual(child, old);
    old.stdin.emit('error', new Error('late old pipe error'));
    assert.equal(client.child, child);
    assert.deepEqual(await client.request('button', {}), {});
  } finally { await client.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
}
`;
  const child = Bun.spawn(['node', '-e', (await build.outputs[0]!.text()) + script], {
    stdout: 'pipe',
    stderr: 'pipe',
  });
  const [code, stdout, stderr] = await Promise.all([
    child.exited,
    new Response(child.stdout).text(),
    new Response(child.stderr).text(),
  ]);
  expect(code, stdout + stderr).toBe(0);
});

function fixture() {
  const client = new SimulatorNativeClient('/unused-helper');
  const native = client as unknown as {
    child?: ChildProcess;
    send(operation: string, args: Record<string, unknown>): Promise<Record<string, unknown>>;
  };
  native.child = {} as ChildProcess;
  const start = spyOn(client, 'start').mockResolvedValue(undefined);
  return { client, native, start };
}

test('a timed out stream creation is stopped by its original ID when creation completes late', async () => {
  const f = fixture();
  const live = new Set<string>();
  let id = '',
    stopId = '';
  let complete!: () => void;
  const created = new Promise<void>((resolve) => {
    complete = resolve;
  });
  const send = spyOn(f.native, 'send').mockImplementation(async (operation, args) => {
    if (operation === 'startStream') {
      id = String(args.streamId);
      throw new Error('creation timed out');
    }
    stopId = String(args.streamId);
    await created;
    live.delete(stopId);
    return {};
  });
  try {
    await expect(
      f.client.stream(
        'device',
        () => {},
        () => {},
      ),
    ).rejects.toThrow('creation timed out');
    expect(stopId).toBe(id);
    live.add(id);
    complete();
    await created;
    await Promise.resolve();
    expect(live.size).toBe(0);
  } finally {
    send.mockRestore();
    f.start.mockRestore();
    await f.client.close();
  }
});

test('failed cleanup invalidates the stuck helper instead of leaving capture alive', async () => {
  const f = fixture();
  const send = spyOn(f.native, 'send').mockRejectedValue(new Error('helper unresponsive'));
  try {
    await expect(
      f.client.stream(
        'device',
        () => {},
        () => {},
      ),
    ).rejects.toThrow('helper unresponsive');
    await Promise.resolve();
    expect(f.native.child).toBeUndefined();
    expect(send.mock.calls.map(([operation]) => operation)).toEqual(['startStream', 'stopStream']);
  } finally {
    send.mockRestore();
    f.start.mockRestore();
    await f.client.close();
  }
});
