import { describe, expect, test } from 'bun:test';
import { WorkspaceIdSchema, type GitDecorationResult } from '@hearth/contracts';

import {
  FileExplorerGitData,
  type FileExplorerGitClock,
} from '../src/renderer/features/files/file-explorer-git-data';

const workspaceId = WorkspaceIdSchema.parse('workspace-file-explorer-git-data');
const clean: GitDecorationResult = { entries: [], didHitLimit: false };

class TestClock implements FileExplorerGitClock {
  nowValue = 0;
  visible = true;
  private nextId = 1;
  private readonly timers = new Map<number, { at: number; callback: () => void }>();

  clearTimer(timer: ReturnType<typeof setTimeout>): void {
    this.timers.delete(timer as unknown as number);
  }

  isVisible(): boolean {
    return this.visible;
  }

  now(): number {
    return this.nowValue;
  }

  setTimer(callback: () => void, delay: number): ReturnType<typeof setTimeout> {
    const id = this.nextId++;
    this.timers.set(id, { at: this.nowValue + delay, callback });
    return id as unknown as ReturnType<typeof setTimeout>;
  }

  advance(milliseconds: number): void {
    this.nowValue += milliseconds;
    for (;;) {
      const ready = [...this.timers.entries()].find(([, timer]) => timer.at <= this.nowValue);
      if (!ready) return;
      this.timers.delete(ready[0]);
      ready[1].callback();
    }
  }

  get pendingTimers(): number {
    return this.timers.size;
  }
}

async function flush(): Promise<void> {
  for (let index = 0; index < 8; index += 1) await Promise.resolve();
}

describe('File Explorer Git data', () => {
  test('loads immediately and coalesces repeated invalidations behind the minimum gap', async () => {
    const clock = new TestClock();
    let calls = 0;
    const data = new FileExplorerGitData(
      workspaceId,
      {
        decorations: async () => {
          calls += 1;
          return clean;
        },
      },
      clock,
    );
    const unsubscribe = data.subscribe(() => undefined);

    data.refreshIfNeeded(true);
    clock.advance(0);
    await flush();
    expect(calls).toBe(1);

    data.invalidate();
    data.invalidate();
    data.invalidate();
    expect(clock.pendingTimers).toBe(1);
    clock.advance(2_999);
    expect(calls).toBe(1);
    clock.advance(1);
    await flush();
    expect(calls).toBe(2);
    unsubscribe();
  });

  test('keeps one trailing refresh when data changes during a request', async () => {
    const clock = new TestClock();
    let resolveFirst!: (result: GitDecorationResult) => void;
    let calls = 0;
    const first = new Promise<GitDecorationResult>((resolve) => {
      resolveFirst = resolve;
    });
    const data = new FileExplorerGitData(
      workspaceId,
      {
        decorations: async () => {
          calls += 1;
          return calls === 1 ? first : clean;
        },
      },
      clock,
    );
    const unsubscribe = data.subscribe(() => undefined);

    data.refreshIfNeeded(true);
    clock.advance(0);
    data.invalidate();
    data.invalidate();
    resolveFirst(clean);
    await flush();
    expect(clock.pendingTimers).toBe(1);
    clock.advance(3_000);
    await flush();
    expect(calls).toBe(2);
    unsubscribe();
  });

  test('does not schedule work while hidden or after the final subscriber leaves', () => {
    const clock = new TestClock();
    clock.visible = false;
    const data = new FileExplorerGitData(workspaceId, { decorations: async () => clean }, clock);
    const unsubscribe = data.subscribe(() => undefined);
    data.refreshIfNeeded(true);
    expect(clock.pendingTimers).toBe(0);

    clock.visible = true;
    data.refreshIfNeeded(true);
    expect(clock.pendingTimers).toBe(1);
    unsubscribe();
    expect(clock.pendingTimers).toBe(0);
  });

  test('reuses equal entry arrays and waits for a new signal after errors', async () => {
    const clock = new TestClock();
    let calls = 0;
    const entry = {
      path: 'src/index.ts',
      area: 'unstaged' as const,
      status: 'modified' as const,
    };
    const data = new FileExplorerGitData(
      workspaceId,
      {
        decorations: async () => {
          calls += 1;
          if (calls === 1) throw new Error('temporary failure');
          return { entries: [{ ...entry }], didHitLimit: false };
        },
      },
      clock,
    );
    const unsubscribe = data.subscribe(() => undefined);

    data.refreshIfNeeded(true);
    clock.advance(0);
    await flush();
    expect(calls).toBe(1);
    expect(clock.pendingTimers).toBe(0);

    data.invalidate();
    clock.advance(3_000);
    await flush();
    const firstEntries = data.getSnapshot().entries;
    expect(calls).toBe(2);

    data.invalidate();
    clock.advance(3_000);
    await flush();
    expect(calls).toBe(3);
    expect(data.getSnapshot().entries).toBe(firstEntries);
    unsubscribe();
  });
});
