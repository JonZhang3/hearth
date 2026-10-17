import { spawn, type ChildProcessWithoutNullStreams } from 'node:child_process';
import type { PowerRequest } from '@hearth/contracts';

type Spawn = typeof spawn;
const ACK = 'hearth-power-ready\n';

/** Holds a logind lock only while the owning Main process keeps its pipe open. */
export class LinuxPowerInhibitor {
  private child?: ChildProcessWithoutNullStreams;
  private timer?: ReturnType<typeof setTimeout>;
  private permanentFailure = false;
  private retryAt = 0;
  status: PowerRequest = { state: 'off', error: null };

  private readonly changed: () => void;
  private readonly spawnProcess: Spawn;

  constructor(changed: () => void, spawnProcess: Spawn = spawn) {
    this.changed = changed;
    this.spawnProcess = spawnProcess;
  }

  resetFailure(): void {
    this.permanentFailure = false;
    this.retryAt = 0;
  }

  start(): void {
    if (this.child || this.permanentFailure || Date.now() < this.retryAt) return;
    this.status = { state: 'requesting', error: null };
    let child: ChildProcessWithoutNullStreams;
    try {
      child = this.spawnProcess(
        'systemd-inhibit',
        [
          '--no-ask-password',
          '--what=sleep:handle-lid-switch',
          '--mode=block',
          '--who=Hearth',
          '--why=Agent tasks are running',
          '/bin/cat',
        ],
        { stdio: 'pipe', shell: false, env: { ...process.env, LC_ALL: 'C' } },
      );
    } catch (error) {
      this.fail(
        undefined,
        (error as NodeJS.ErrnoException).code === 'ENOENT' ? 'unavailable' : 'service',
      );
      return;
    }
    this.child = child;
    let output = '';
    let diagnostic = '';
    child.stdout.on('data', (chunk: Buffer) => {
      if (this.child !== child || this.status.state !== 'requesting') return;
      output = (output + chunk.toString()).slice(0, 1024);
      if (output.includes(ACK)) {
        this.clearTimeout();
        this.status = { state: 'requested', error: null };
        this.changed();
      }
    });
    child.stderr.on('data', (chunk: Buffer) => {
      diagnostic = (diagnostic + chunk.toString()).slice(-4096);
    });
    // Keep error listeners through close: a deliberate stop can race spawn and pipe errors.
    child.on('error', (error: NodeJS.ErrnoException) =>
      this.fail(child, error.code === 'ENOENT' ? 'unavailable' : 'service'),
    );
    child.stdin.on('error', () => {
      // Exit diagnostics distinguish denied authorization from a transient broken pipe.
      if (this.child !== child || this.timer) return;
      this.timer = setTimeout(() => this.fail(child, 'service'), 1000);
      this.timer.unref();
    });
    child.on('exit', () =>
      this.fail(
        child,
        /access denied|permission denied|not authorized|authentication.*required|interactive authentication/i.test(
          diagnostic,
        )
          ? 'permission'
          : 'service',
      ),
    );
    child.on('close', () => {
      child.removeAllListeners();
      child.stdin.removeAllListeners();
      child.stdout.removeAllListeners();
      child.stderr.removeAllListeners();
    });
    this.timer = setTimeout(() => this.fail(child, 'service'), 5000);
    this.timer.unref();
    child.stdin.write(ACK);
  }

  stop(): void {
    this.clearTimeout();
    const child = this.child;
    this.child = undefined;
    child?.stdin.destroy();
    this.retryAt = 0;
    // Preserve the reason future tasks cannot acquire a lock until preferences reset it.
    if (!this.permanentFailure) this.status = { state: 'off', error: null };
  }

  private fail(
    child: ChildProcessWithoutNullStreams | undefined,
    error: PowerRequest['error'],
  ): void {
    if (child && this.child !== child) return;
    this.clearTimeout();
    this.child = undefined;
    child?.stdin.destroy();
    this.permanentFailure = error === 'unavailable' || error === 'permission';
    this.retryAt = Date.now() + 30_000;
    this.status = { state: 'failed', error };
    this.changed();
  }

  private clearTimeout(): void {
    if (this.timer) clearTimeout(this.timer);
    this.timer = undefined;
  }
}
