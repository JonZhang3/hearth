import { spawn, spawnSync, type ChildProcessWithoutNullStreams } from 'node:child_process';
import type { Readable } from 'node:stream';

import { getModelVariant, getReasoningEffort, REASONING_EFFORT_OFF } from '@hearth/core';

import { HearthRuntimeError } from './errors.ts';
import type { InternalProcessRegistry } from './internal-process-registry.ts';
import { KeyedOperationQueue } from './keyed-operation-queue.ts';
import type { CommitMessageProviderLaunch } from './provider-registry.ts';

export const COMMIT_MESSAGE_GENERATION_TIMEOUT_MS = 60_000;
export const COMMIT_MESSAGE_OUTPUT_LIMIT_BYTES = 4 * 1024 * 1024;

/** Builds the fixed non-interactive command for one supported Provider. */
export function buildCommitMessageCommand(
  launch: CommitMessageProviderLaunch,
  cwd: string,
): string[] {
  const { kind, selection } = launch;
  const effort = getReasoningEffort(selection);
  if (kind === 'codex')
    return [
      'exec',
      '--ephemeral',
      '--skip-git-repo-check',
      '-s',
      'read-only',
      '--model',
      selection.model,
      ...(effort ? ['-c', `model_reasoning_effort=${effort}`] : []),
    ];
  if (kind === 'claude')
    return [
      '-p',
      '--output-format',
      'text',
      '--model',
      selection.model,
      '--permission-mode',
      'plan',
      ...(effort && effort !== REASONING_EFFORT_OFF ? ['--effort', effort] : []),
    ];
  if (kind === 'opencode') {
    const variant = getModelVariant(selection);
    return [
      'run',
      '--model',
      selection.model,
      '--agent',
      'plan',
      '--format',
      'default',
      ...(variant ? ['--variant', variant] : []),
      ...(launch.serverUrl ? ['--attach', launch.serverUrl, '--dir', cwd] : []),
    ];
  }
  return [
    '--print',
    '--no-session',
    '--no-tools',
    '--no-extensions',
    '--no-skills',
    '--no-context-files',
    '--mode',
    'text',
    '--model',
    selection.model,
    ...(effort ? ['--thinking', effort] : []),
  ];
}

/** Runs bounded one-shot text processes; callers may supply a restricted auxiliary command. */
export class CommitMessageTextGenerator {
  private readonly children = new Set<ChildProcessWithoutNullStreams>();
  private readonly codexHomeOperations = new KeyedOperationQueue<string>();

  constructor(private readonly processRegistry?: InternalProcessRegistry) {}

  generate(
    launch: CommitMessageProviderLaunch,
    cwd: string,
    prompt: string,
    signal: AbortSignal,
    command?: string[],
  ): Promise<string> {
    if (signal.aborted) return Promise.reject(cancelledError(launch.kind));
    const start = () => {
      if (signal.aborted) throw cancelledError(launch.kind);
      return this.run(launch, cwd, prompt, signal, command);
    };
    const operation =
      launch.kind === 'codex'
        ? this.codexHomeOperations.enqueue(launch.environment.CODEX_HOME ?? '__system__', start)
        : start();
    operation.catch(() => undefined);
    // Auxiliary callers clean their temporary directory only after process termination.
    if (command) return operation;
    let rejectCancellation!: (reason: unknown) => void;
    const cancellation = new Promise<never>((_resolve, reject) => {
      rejectCancellation = reject;
    });
    const onAbort = () => rejectCancellation(cancelledError(launch.kind));
    signal.addEventListener('abort', onAbort, { once: true });
    return Promise.race([operation, cancellation]).finally(() =>
      signal.removeEventListener('abort', onAbort),
    );
  }

  /** Stops every generation process still owned by the Runtime. */
  async close(): Promise<void> {
    await Promise.all([...this.children].map((child) => terminateProcessTree(child)));
  }

  private run(
    launch: CommitMessageProviderLaunch,
    cwd: string,
    prompt: string,
    signal: AbortSignal,
    command?: string[],
  ): Promise<string> {
    return new Promise((resolve, reject) => {
      let child: ChildProcessWithoutNullStreams;
      try {
        child = spawn(launch.executable, command ?? buildCommitMessageCommand(launch, cwd), {
          cwd,
          env: launch.environment,
          stdio: ['pipe', 'pipe', 'pipe'],
          windowsHide: true,
        });
      } catch (error) {
        reject(startFailure(launch, error));
        return;
      }
      this.children.add(child);
      const releasePid = this.processRegistry?.track(child);
      let outputExceeded = false;
      let settled = false;
      let stopTask: Promise<void> | undefined;
      const finish = (action: () => void): void => {
        if (settled) return;
        settled = true;
        clearTimeout(timeout);
        signal.removeEventListener('abort', onAbort);
        if (command && stopTask) void stopTask.then(action, action);
        else action();
      };
      let stopped = false;
      const stop = (): void => {
        if (stopped) return;
        stopped = true;
        stopTask = terminateProcessTree(child);
      };
      const collect = (stream: Readable): Buffer[] => {
        const chunks: Buffer[] = [];
        let bytes = 0;
        stream.on('data', (chunk: Buffer) => {
          if (outputExceeded) return;
          bytes += chunk.byteLength;
          if (bytes > (command ? 8_192 : COMMIT_MESSAGE_OUTPUT_LIMIT_BYTES)) {
            outputExceeded = true;
            stop();
            return;
          }
          chunks.push(chunk);
        });
        return chunks;
      };
      const onAbort = (): void => {
        stop();
        finish(() => reject(cancelledError(launch.kind)));
      };
      const timeout = setTimeout(() => {
        stop();
        finish(() =>
          reject(
            new HearthRuntimeError(
              'TEXT_GENERATION_TIMEOUT',
              'Commit-message generation timed out.',
              true,
              launch.kind,
            ),
          ),
        );
      }, COMMIT_MESSAGE_GENERATION_TIMEOUT_MS);
      timeout.unref();
      signal.addEventListener('abort', onAbort, { once: true });
      const stdoutChunks = collect(child.stdout);
      const stderrChunks = collect(child.stderr);
      child.stdin.on('error', () => undefined);
      child.once('error', (error) => {
        this.children.delete(child);
        releasePid?.();
        finish(() => reject(startFailure(launch, error)));
      });
      child.once('close', (code) => {
        this.children.delete(child);
        releasePid?.();
        finish(() => {
          const stdout = Buffer.concat(stdoutChunks).toString('utf8');
          const stderr = Buffer.concat(stderrChunks).toString('utf8');
          if (outputExceeded) {
            reject(
              new HearthRuntimeError(
                'TEXT_GENERATION_OUTPUT_LIMIT',
                `${launch.displayName} produced too much output.`,
                false,
                launch.kind,
              ),
            );
            return;
          }
          if (code !== 0) {
            const detail = failureExcerpt(stderr || stdout);
            reject(
              new HearthRuntimeError(
                'TEXT_GENERATION_FAILED',
                detail
                  ? `${launch.displayName} failed: ${detail}`
                  : `${launch.displayName} exited without generating a commit message.`,
                true,
                launch.kind,
              ),
            );
            return;
          }
          if (!stdout.trim()) {
            reject(
              new HearthRuntimeError(
                'TEXT_GENERATION_EMPTY',
                `${launch.displayName} returned an empty response.`,
                true,
                launch.kind,
              ),
            );
            return;
          }
          resolve(stdout);
        });
      });
      try {
        child.stdin.end(prompt);
      } catch (error) {
        stop();
        finish(() => reject(startFailure(launch, error)));
      }
    });
  }
}

export function cancelledError(kind?: CommitMessageProviderLaunch['kind']): HearthRuntimeError {
  return new HearthRuntimeError(
    'TEXT_GENERATION_CANCELLED',
    'Commit-message generation was cancelled.',
    true,
    kind,
  );
}

function startFailure(launch: CommitMessageProviderLaunch, error: unknown): HearthRuntimeError {
  const missing = error instanceof Error && 'code' in error && error.code === 'ENOENT';
  return new HearthRuntimeError(
    'TEXT_GENERATION_FAILED',
    missing
      ? `${launch.executable} was not found. Check the Provider binary path in Settings.`
      : `${launch.displayName} could not be started.`,
    true,
    launch.kind,
  );
}

function failureExcerpt(value: string): string | null {
  const cleaned = value
    .replace(/\u001b(?:\[[0-?]*[ -/]*[@-~]|\][^\u0007\u001b\r\n]*(?:\u0007|\u001b\\))/g, '')
    .replace(/[\p{Cc}\p{Cf}]+/gu, ' ')
    .replace(/\s+/g, ' ')
    .trim();
  if (!cleaned) return null;
  return cleaned.length > 240 ? `${cleaned.slice(0, 240).trimEnd()}...` : cleaned;
}

async function terminateProcessTree(child: ChildProcessWithoutNullStreams): Promise<void> {
  if (child.exitCode !== null || !child.pid) return;
  if (process.platform === 'win32') {
    spawnSync('taskkill.exe', ['/pid', String(child.pid), '/t', '/f'], {
      stdio: 'ignore',
      windowsHide: true,
    });
  }
  try {
    child.kill('SIGKILL');
  } catch {
    return;
  }
  await new Promise<void>((resolve) => {
    const fallback = setTimeout(resolve, 2_000);
    fallback.unref();
    child.once('close', () => {
      clearTimeout(fallback);
      resolve();
    });
  });
}
