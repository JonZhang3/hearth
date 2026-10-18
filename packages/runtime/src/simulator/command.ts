import type { ChildProcess } from 'node:child_process';
import { ProcessSupervisor } from '../process-supervisor.ts';
import { HearthRuntimeError } from '../errors.ts';

/** Bounded, shell-free commands. A timed-out mutation is never retried. */
export class SimulatorCommands {
  readonly processes = new ProcessSupervisor();

  async run(
    executable: string,
    args: string[],
    options: {
      timeout?: number;
      maxBytes?: number;
      mutation?: boolean;
      env?: NodeJS.ProcessEnv;
    } = {},
  ): Promise<Buffer> {
    return new Promise((resolve, reject) => {
      const child = this.processes.spawn(executable, args, {
        stdio: ['ignore', 'pipe', 'pipe'],
        env: options.env ?? process.env,
      });
      const chunks: Buffer[] = [];
      let size = 0,
        stderr = '',
        settled = false;
      const finish = (error?: Error) => {
        if (settled) return;
        settled = true;
        clearTimeout(timer);
        if (error) {
          void this.processes.stop(child);
          reject(error);
        } else resolve(Buffer.concat(chunks));
      };
      const timer = setTimeout(
        () =>
          finish(
            new HearthRuntimeError(
              options.mutation ? 'outcome_unknown' : 'timeout',
              'The device operation exceeded its deadline. Recheck the device before retrying.',
            ),
          ),
        options.timeout ?? 10_000,
      );
      child.stdout?.on('data', (data: Buffer) => {
        size += data.length;
        if (size > (options.maxBytes ?? 4 * 1024 * 1024))
          finish(new HearthRuntimeError('output_limit', 'Device output exceeded its limit.'));
        else chunks.push(data);
      });
      child.stderr?.on('data', (data: Buffer) => {
        stderr = (stderr + data.toString()).slice(-2048);
      });
      child.once('error', (error) =>
        finish(new HearthRuntimeError('setup_required', error.message)),
      );
      child.once('close', (code) =>
        finish(
          code === 0
            ? undefined
            : new HearthRuntimeError(
                'device_operation_failed',
                stderr.trim() || `Device command exited with code ${code}.`,
              ),
        ),
      );
    });
  }

  spawn(executable: string, args: string[], env?: NodeJS.ProcessEnv): ChildProcess {
    return this.processes.spawn(executable, args, {
      stdio: ['pipe', 'pipe', 'pipe'],
      env: env ?? process.env,
    });
  }

  close(): Promise<void> {
    return this.processes.dispose();
  }
}

export function pngDimensions(data: Buffer): { width: number; height: number } {
  if (
    data.length < 33 ||
    !data.subarray(0, 8).equals(Buffer.from([137, 80, 78, 71, 13, 10, 26, 10])) ||
    data.toString('ascii', 12, 16) !== 'IHDR'
  )
    throw new HearthRuntimeError('invalid_image', 'The device did not return a valid PNG.');
  const width = data.readUInt32BE(16),
    height = data.readUInt32BE(20);
  if (!width || !height || width > 16384 || height > 16384 || width * height > 64_000_000)
    throw new HearthRuntimeError(
      'invalid_image',
      'The screenshot dimensions exceed the supported limit.',
    );
  return { width, height };
}
