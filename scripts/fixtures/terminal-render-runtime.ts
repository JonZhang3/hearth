import { HeadlessTerminalModel } from '../../packages/runtime/src/headless-terminal-model';
import { TerminalOperationQueue } from '../../packages/runtime/src/terminal-operation-queue';
const pty = require(process.env.HEARTH_TEST_PTY_MODULE!);
const model = new HeadlessTerminalModel(100, 30);
const output = new TerminalOperationQueue();
const child = pty.spawn(process.env.HEARTH_TEST_NODE!, [process.env.HEARTH_TEST_PRODUCER!], {
  cols: 100,
  rows: 30,
  env: process.env,
});
const port = (
  process as unknown as {
    parentPort: {
      postMessage(value: unknown): void;
      on(
        event: string,
        callback: (event: { data: { kind: string; id: number; data: string } }) => void,
      ): void;
    };
  }
).parentPort;
child.onData((data: string) => {
  const at = performance.now();
  output.enqueueOutput(data, Buffer.byteLength(data), async (data) => {
    await model.write(data);
    port.postMessage({ kind: 'data', data, parseMs: performance.now() - at });
  });
});
port.on('message', ({ data }) => {
  if (data.kind === 'write') {
    child.write(data.data);
    port.postMessage({ kind: 'ack', id: data.id });
  } else if (data.kind === 'stop') {
    child.kill();
    model.dispose();
    process.exit(0);
  }
});
