import { HeadlessTerminalModel } from '../../packages/runtime/src/headless-terminal-model';
import { TerminalOperationQueue } from '../../packages/runtime/src/terminal-operation-queue';
import { TerminalOutputFlow } from '../../packages/runtime/src/terminal-output-flow';
import type { TerminalSessionId } from '../../packages/contracts/src/terminal';

const pty = require(process.env.HEARTH_TEST_PTY_MODULE!);
const fs = require('node:fs');
const config = JSON.parse(fs.readFileSync(process.env.HEARTH_TEST_PROVIDER_CONFIG!, 'utf8'));
const port = (
  process as unknown as {
    parentPort: {
      postMessage(value: unknown): void;
      on(event: string, callback: (event: { data: any }) => void): void;
    };
  }
).parentPort;
const model = new HeadlessTerminalModel(110, 36, {
  kittyKeyboard: true,
  respond: (data) => child?.write(data),
});
const queue = new TerminalOperationQueue();
let child: any;
let receivedAt = 0;
const flow = new TerminalOutputFlow({
  sessionId: 'test' as TerminalSessionId,
  publishData: (event) =>
    port.postMessage({
      kind: 'data',
      event,
      runtimeAt: performance.now(),
      parseMs: performance.now() - receivedAt,
    }),
  requireSnapshot: () =>
    port.postMessage({ kind: 'failure', reason: 'Unexpected snapshot recovery' }),
  pauseProducer: () => child.pause(),
  resumeProducer: () => child.resume(),
});
port.on('message', ({ data }) => {
  if (data.kind === 'start') {
    child = pty.spawn(config.executable, config.args, {
      cwd: config.cwd,
      env: config.env,
      cols: 110,
      rows: 36,
    });
    child.onData((text: string) => {
      const at = performance.now();
      const bytes = flow.reserve(text);
      queue.enqueueOutput(text, bytes, async (batch, reserved) => {
        try {
          await model.write(batch, { respond: true });
          receivedAt = at;
          flow.commit(batch, reserved);
        } catch (error) {
          port.postMessage({ kind: 'failure', reason: String(error) });
        }
      });
    });
    child.onExit(() => port.postMessage({ kind: 'exit' }));
  } else if (data.kind === 'write') {
    child.write(data.data);
    port.postMessage({ kind: 'ack', id: data.id });
  } else if (data.kind === 'output-ack') flow.acknowledge(data.sequence, data.bytes);
  else if (data.kind === 'stop') {
    child?.kill();
    model.dispose();
    process.exit(0);
  }
});
