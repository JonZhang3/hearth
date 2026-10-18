import { randomUUID } from 'node:crypto';
import type { ChildProcess } from 'node:child_process';
import { z } from 'zod';
import { SimulatorCommands } from './command.ts';
import { SimulatorFrameParser, simulatorFrame } from './protocol.ts';
import { HearthRuntimeError } from '../errors.ts';

const Reply = z.object({
  requestId: z.string(),
  result: z.record(z.string(), z.unknown()).optional(),
  error: z.string().optional(),
});
const VideoMetadata = z.object({
  streamId: z.string().uuid(),
  timestamp: z.number().int().nonnegative(),
});
export interface SimulatorVideoFrame {
  data: Buffer;
  timestamp: number;
}

/** A single helper generation; pending mutations are rejected rather than replayed after a crash. */
export class SimulatorNativeClient {
  private child?: ChildProcess;
  private starting?: Promise<void>;
  private readonly commands = new SimulatorCommands();
  private readonly pending = new Map<
    string,
    {
      resolve: (result: Record<string, unknown>) => void;
      reject: (error: Error) => void;
      timer: ReturnType<typeof setTimeout>;
    }
  >();
  private readonly streams = new Map<
    string,
    { frame: (frame: SimulatorVideoFrame) => void; failed: (error: Error) => void }
  >();
  constructor(
    private readonly executable: string,
    private readonly environment?: NodeJS.ProcessEnv,
  ) {}

  private fail(error: Error): void {
    const child = this.child;
    this.child = undefined;
    this.starting = undefined;
    for (const request of this.pending.values()) {
      clearTimeout(request.timer);
      request.reject(error);
    }
    this.pending.clear();
    for (const stream of this.streams.values()) stream.failed(error);
    this.streams.clear();
    if (child) void this.commands.processes.stop(child);
  }

  async start(): Promise<void> {
    if (this.starting) return this.starting;
    this.starting = (async () => {
      const child = this.commands.spawn(this.executable, [], this.environment);
      this.child = child;
      // Writable streams emit 'error' in addition to invoking write callbacks.
      // Observe it for this child only so a broken pipe cannot crash the Runtime.
      child.stdin?.on('error', () => {
        if (this.child === child)
          this.fail(
            new HearthRuntimeError('outcome_unknown', 'The native input connection closed.'),
          );
      });
      const parser = new SimulatorFrameParser((type, payload) => {
        if (type === 1) {
          const reply = Reply.parse(JSON.parse(payload.toString()));
          const request = this.pending.get(reply.requestId);
          if (!request) return;
          this.pending.delete(reply.requestId);
          clearTimeout(request.timer);
          if (reply.error)
            request.reject(new HearthRuntimeError('device_operation_failed', reply.error));
          else request.resolve(reply.result ?? {});
        } else if (type === 3) {
          if (payload.length < 4) throw new Error('Missing video metadata.');
          const size = payload.readUInt32LE(0);
          if (size > 4096 || size + 4 >= payload.length) throw new Error('Invalid video metadata.');
          const metadata = VideoMetadata.parse(
            JSON.parse(payload.subarray(4, size + 4).toString()),
          );
          this.streams
            .get(metadata.streamId)
            ?.frame({ data: payload.subarray(size + 4), timestamp: metadata.timestamp });
        }
      });
      child.stdout?.on('data', (chunk: Buffer) => {
        if (this.child === child) {
          try {
            parser.push(chunk);
          } catch {
            this.fail(
              new HearthRuntimeError(
                'invalid_protocol',
                'The native helper returned an invalid frame.',
              ),
            );
          }
        }
      });
      child.stderr?.resume();
      child.once('error', () => {
        if (this.child === child)
          this.fail(
            new HearthRuntimeError(
              'setup_required',
              'The native simulator helper could not start.',
            ),
          );
      });
      child.once('exit', () => {
        if (this.child === child)
          this.fail(
            new HearthRuntimeError(
              'outcome_unknown',
              'The native simulator helper exited. Recheck device state before retrying.',
            ),
          );
      });
      let result: Record<string, unknown>;
      try {
        result = await this.send('hello', {}, 30_000);
      } catch (error) {
        if (this.child === child) this.fail(error as Error);
        throw error;
      }
      if (result.version !== 1) {
        this.fail(new HearthRuntimeError('invalid_protocol', 'Unsupported native helper version.'));
        throw new Error('Unsupported native helper version.');
      }
    })();
    return this.starting;
  }

  private send(
    operation: string,
    args: Record<string, unknown>,
    timeout = 10_000,
  ): Promise<Record<string, unknown>> {
    return new Promise((resolve, reject) => {
      const requestId = randomUUID();
      const timer = setTimeout(() => {
        this.pending.delete(requestId);
        reject(
          new HearthRuntimeError(
            'outcome_unknown',
            'The helper request timed out. Its outcome may be unknown.',
          ),
        );
      }, timeout);
      this.pending.set(requestId, { resolve, reject, timer });
      const child = this.child;
      child?.stdin?.write(
        simulatorFrame(1, Buffer.from(JSON.stringify({ ...args, requestId, operation }))),
        (error) => {
          if (error && this.child === child)
            this.fail(
              new HearthRuntimeError('outcome_unknown', 'The native input connection closed.'),
            );
        },
      );
    });
  }

  async request(
    operation: string,
    args: Record<string, unknown>,
  ): Promise<Record<string, unknown>> {
    await this.start();
    return this.send(operation, args);
  }

  async stream(
    udid: string,
    frame: (frame: SimulatorVideoFrame) => void,
    failed: (error: Error) => void,
  ): Promise<() => Promise<void>> {
    await this.start();
    const child = this.child;
    const streamId = randomUUID();
    this.streams.set(streamId, { frame, failed });
    try {
      await this.send('startStream', { udid, streamId }, 30_000);
    } catch (error) {
      this.streams.delete(streamId);
      // Creation may complete after its reply deadline. Stop that exact helper's stream,
      // and terminate it if cleanup also stalls rather than orphaning native capture.
      void this.stopStream(streamId, child);
      throw error;
    }
    return async () => {
      this.streams.delete(streamId);
      await this.stopStream(streamId, child);
    };
  }

  private async stopStream(streamId: string, child: ChildProcess | undefined): Promise<void> {
    if (!child || this.child !== child) return;
    try {
      await this.send('stopStream', { streamId });
    } catch (error) {
      if (this.child === child)
        this.fail(error instanceof Error ? error : new Error(String(error)));
    }
  }

  async close(): Promise<void> {
    this.fail(new HearthRuntimeError('runtime_closing', 'The simulator helper is closing.'));
    await this.commands.close();
  }
}
