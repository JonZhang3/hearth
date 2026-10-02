import { spawn } from 'node:child_process';
import type { SpawnOptions } from '@anthropic-ai/claude-agent-sdk';
import type {
  InternalProcessOwner,
  InternalProcessRegistry,
} from '../internal-process-registry.ts';

const STDERR_TAIL_LIMIT = 8192;

/** Tracks a single SDK query's child and diagnostics without owning cancellation or shutdown. */
export function createTrackedClaudeProcess(
  registry: InternalProcessRegistry,
  owner: InternalProcessOwner,
) {
  let stderrTail = '';
  let stderrClosed: Promise<void> = Promise.resolve();
  const spawnChild = (options: SpawnOptions) => {
    stderrTail = '';
    const child = spawn(options.command, options.args, {
      cwd: options.cwd,
      env: options.env,
      signal: options.signal,
      stdio: ['pipe', 'pipe', 'pipe'],
      windowsHide: true,
    });
    registry.track(child, owner);
    // The SDK only collects stderr for its built-in spawner, so custom children drain it here.
    child.stderr.setEncoding('utf8');
    child.stderr.on('data', (chunk: string) => {
      stderrTail = (stderrTail + chunk).slice(-STDERR_TAIL_LIMIT);
    });
    stderrClosed = new Promise((resolve) => {
      child.stderr.once('close', resolve);
      child.stderr.once('error', () => resolve());
    });
    return child;
  };
  return {
    spawn: spawnChild,
    async withDiagnostics(error: unknown): Promise<Error> {
      const original = error instanceof Error ? error : new Error(String(error));
      // Process exit may precede the last pipe data; a descendant can also keep stderr open.
      let timeout: ReturnType<typeof setTimeout> | undefined;
      try {
        await Promise.race([
          stderrClosed,
          new Promise<void>((resolve) => {
            timeout = setTimeout(resolve, 250);
          }),
        ]);
      } finally {
        clearTimeout(timeout);
      }
      const detail = stderrTail.trim();
      if (!detail || original.message.includes(detail)) return original;
      const enriched = new Error(`${original.message}. stderr: ${detail}`, { cause: original });
      enriched.name = original.name;
      return enriched;
    },
  };
}
