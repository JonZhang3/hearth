import { utilityProcess, type UtilityProcess } from 'electron';
import { join } from 'node:path';
import { existsSync } from 'node:fs';
import { prepareRuntimeForceKill } from './runtime-process-tree';
import type { SkillCliResult } from '../../../../packages/runtime/src/skill-maintenance';

/** Main owns fixed-entry CLI workers, their bounded output, and descendant cleanup. */
export class SkillsCliHost {
  private closed = false;
  private readonly workers = new Set<UtilityProcess>();
  constructor(
    private readonly worker: string,
    private readonly resources: string,
  ) {}

  run(args: string[], environment: Record<string, string>): Promise<SkillCliResult> {
    if (this.closed) return Promise.reject(new Error('Skills CLI host is closing.'));
    const entry = join(this.resources, 'node_modules', 'skills', 'bin', 'cli.mjs');
    if (!existsSync(entry)) return Promise.reject(new Error('Bundled Skills CLI is missing.'));
    return new Promise((resolve, reject) => {
      const child = utilityProcess.fork(this.worker, [], {
        serviceName: 'Hearth Skills',
        stdio: 'pipe',
        env: environment,
      });
      this.workers.add(child);
      const stdout: Buffer[] = [];
      let stdoutBytes = 0;
      let stderr = '';
      let failure: Error | undefined;
      const stop = async (reason: string) => {
        if (failure || !this.workers.has(child)) return;
        failure = new Error(reason);
        if (child.pid) {
          const cleanup = await prepareRuntimeForceKill(child.pid).catch(() => undefined);
          if (this.workers.has(child))
            await cleanup?.(() => this.workers.has(child)).catch(() => child.kill());
        }
        child.kill();
      };
      const timer = setTimeout(() => void stop('Skill update timed out.'), 10 * 60_000);
      child.stdout?.on('data', (chunk: Buffer) => {
        stdoutBytes += chunk.length;
        if (stdoutBytes > 1024 * 1024) {
          void stop('Skills CLI output exceeded its limit.');
          return;
        }
        stdout.push(chunk);
      });
      child.stderr?.on('data', (chunk: Buffer) => {
        stderr = (stderr + chunk.toString()).slice(-10 * 1024);
      });
      child.once('exit', (code) => {
        clearTimeout(timer);
        this.workers.delete(child);
        if (failure) reject(failure);
        else resolve({ code, stdout: Buffer.concat(stdout).toString('utf8'), stderr });
      });
      child.once('message', (message: unknown) => {
        if (
          message &&
          typeof message === 'object' &&
          'type' in message &&
          message.type === 'skills.cli.ready'
        )
          child.postMessage({ entry, args });
        else void stop('Skills CLI worker did not initialize.');
      });
    });
  }

  async close(): Promise<void> {
    this.closed = true;
    await Promise.all(
      [...this.workers].map(async (child) => {
        if (child.pid) {
          const cleanup = await prepareRuntimeForceKill(child.pid).catch(() => undefined);
          await cleanup?.(() => this.workers.has(child)).catch(() => undefined);
        }
        child.kill();
      }),
    );
  }
}
