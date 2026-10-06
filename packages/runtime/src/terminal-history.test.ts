import { describe, expect, spyOn, test } from 'bun:test';
import {
  mkdtempSync,
  mkdirSync,
  rmSync,
  readdirSync,
  readFileSync,
  renameSync,
  statSync,
} from 'node:fs';
import * as fs from 'node:fs';
import { createHash } from 'node:crypto';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { TerminalHistoryStore } from './terminal-history.ts';

describe('Terminal history store', () => {
  test('retains a bounded UTF-8 tail without rebuilding the full history per append', () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-terminal-history-'));
    try {
      const store = new TerminalHistoryStore(directory, {
        paneLimitBytes: 10,
        flushDelayMs: 60_000,
      });
      store.append('workspace-1', 'pane-1', '12345');
      store.append('workspace-1', 'pane-1', '67890');
      store.append('workspace-1', 'pane-1', '中文');
      expect(store.read('workspace-1', 'pane-1')).toBe('7890中文');
      store.close();

      const reopened = new TerminalHistoryStore(directory, { paneLimitBytes: 10 });
      expect(reopened.read('workspace-1', 'pane-1')).toBe('7890中文');
      reopened.close();
    } finally {
      rmSync(directory, { recursive: true, force: true });
    }
  });

  test('keeps only the newest chunks during a sustained output burst', () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-terminal-history-'));
    try {
      const store = new TerminalHistoryStore(directory, {
        paneLimitBytes: 64,
        flushDelayMs: 60_000,
      });
      for (let index = 0; index < 2_000; index += 1) store.append('workspace-1', 'pane-1', 'ab');
      expect(store.read('workspace-1', 'pane-1')).toBe('ab'.repeat(32));
      store.close();
    } finally {
      rmSync(directory, { recursive: true, force: true });
    }
  });

  test('deletes both cached and durable history for graceful ordinary-session shutdown', () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-terminal-history-'));
    try {
      const store = new TerminalHistoryStore(directory);
      store.append('workspace-1', 'pane-1', 'old output');
      store.flush();
      store.delete('workspace-1', 'pane-1');
      expect(store.read('workspace-1', 'pane-1')).toBe('');
      store.close();

      const reopened = new TerminalHistoryStore(directory);
      expect(reopened.read('workspace-1', 'pane-1')).toBe('');
      reopened.close();
    } finally {
      rmSync(directory, { recursive: true, force: true });
    }
  });
});

/** Inspects reachable payload, rather than trusting the Store's byte counter alone. */
function cachedPayload(store: TerminalHistoryStore): number {
  const entries = (store as unknown as { entries: Map<string, { chunks: Buffer[] }> }).entries;
  return [...entries.values()].reduce(
    (total, entry) => total + entry.chunks.reduce((sum, chunk) => sum + chunk.length, 0),
    0,
  );
}

function withHistory(run: (directory: string) => void): void {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-history-budget-'));
  try {
    run(directory);
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
}

function historyPath(directory: string, pane: string): string {
  return join(directory, `${createHash('sha256').update(`workspace\0${pane}`).digest('hex')}.ansi`);
}

describe('Terminal history memory budget', () => {
  test('evicts the least recently used payload, including active panes, without losing history', () => {
    withHistory((directory) => {
      const store = new TerminalHistoryStore(directory, {
        memoryLimitBytes: 8,
        paneLimitBytes: 4,
        flushDelayMs: 60_000,
      });
      store.setActive('workspace', 'a', true);
      store.setActive('workspace', 'b', true);
      store.append('workspace', 'a', 'aaaa');
      store.append('workspace', 'b', 'bbbb');
      expect(store.read('workspace', 'a')).toBe('aaaa');
      store.append('workspace', 'c', 'cccc');
      expect(cachedPayload(store)).toBeLessThanOrEqual(8);
      expect(readFileSync(historyPath(directory, 'b'), 'utf8')).toBe('bbbb');
      expect(store.read('workspace', 'b')).toBe('bbbb');
      store.append('workspace', 'a', 'xx');
      expect(store.read('workspace', 'a')).toBe('aaxx');
      expect(cachedPayload(store)).toBeLessThanOrEqual(8);
      store.close();
      expect(cachedPayload(store)).toBe(0);
      const restored = new TerminalHistoryStore(directory);
      expect(restored.read('workspace', 'a')).toBe('aaxx');
      expect(restored.read('workspace', 'b')).toBe('bbbb');
      expect(restored.read('workspace', 'c')).toBe('cccc');
      restored.close();
    });
  });

  test('releases stopped panes and clears their delayed flush without dropping the UTF-8 tail', () => {
    withHistory((directory) => {
      const store = new TerminalHistoryStore(directory, { paneLimitBytes: 8 });
      store.setActive('workspace', 'a', true);
      store.append('workspace', 'a', '123456中文');
      store.setActive('workspace', 'a', false);
      expect(cachedPayload(store)).toBe(0);
      expect(store.read('workspace', 'a')).toBe('56中文');
      store.setActive('workspace', 'a', true);
      store.append('workspace', 'a', 'x');
      expect(store.read('workspace', 'a')).toBe('6中文x');
      store.close();
    });
  });

  test('drops references to consumed chunks immediately during sustained output', () => {
    withHistory((directory) => {
      const store = new TerminalHistoryStore(directory, { paneLimitBytes: 8 });
      for (let index = 0; index < 500; index++) store.append('workspace', 'a', 'ab');
      expect(cachedPayload(store)).toBe(8);
      expect(store.read('workspace', 'a')).toBe('abababab');
      store.close();
    });
  });

  test('retains dirty payload after an eviction write fails and permits recovery', () => {
    const report = spyOn(console, 'error').mockImplementation(() => {});
    try {
      withHistory((directory) => {
        const destination = historyPath(directory, 'a');
        mkdirSync(destination);
        const store = new TerminalHistoryStore(directory, { memoryLimitBytes: 4 });
        expect(() => store.append('workspace', 'a', '中文')).toThrow();
        expect(cachedPayload(store)).toBe(6);
        expect(() => store.setActive('workspace', 'a', false)).toThrow();
        expect(cachedPayload(store)).toBe(6);
        expect(report).toHaveBeenCalledTimes(1);
        expect(readdirSync(directory).filter((name) => name.endsWith('.tmp'))).toHaveLength(0);
        rmSync(destination, { recursive: true });
        store.setActive('workspace', 'a', false);
        expect(cachedPayload(store)).toBe(0);
        expect(store.read('workspace', 'a')).toBe('中文');
        expect(cachedPayload(store)).toBe(0);
        store.close();
      });
    } finally {
      report.mockRestore();
    }
  });

  test('disk eviction cannot resurrect a cached inactive history on the next flush', () => {
    withHistory((directory) => {
      const store = new TerminalHistoryStore(directory, { globalLimitBytes: 4 });
      store.append('workspace', 'a', 'aaaa');
      store.flush();
      store.setActive('workspace', 'b', true);
      store.append('workspace', 'b', 'bbbb');
      store.flush();
      expect(readdirSync(directory).filter((file) => file.endsWith('.ansi'))).toHaveLength(1);
      expect(store.read('workspace', 'a')).toBe('');
      store.flush();
      expect(readdirSync(directory).filter((file) => file.endsWith('.ansi'))).toHaveLength(1);
      expect(store.read('workspace', 'b')).toBe('bbbb');
      store.close();
    });
  });

  test('also bounds metadata for empty histories', () => {
    withHistory((directory) => {
      const store = new TerminalHistoryStore(directory);
      for (let index = 0; index < 300; index++) store.read('workspace', String(index));
      const entries = (store as unknown as { entries: Map<string, unknown> }).entries;
      expect(entries.size).toBeLessThanOrEqual(128);
      store.close();
    });
  });

  test('persists during sustained output instead of continually postponing the timer', async () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-history-flush-'));
    const store = new TerminalHistoryStore(directory, { flushDelayMs: 10 });
    try {
      store.append('workspace', 'a', 'start');
      const writer = setInterval(() => store.append('workspace', 'a', 'x'), 2);
      try {
        await Bun.sleep(50);
        expect(readFileSync(historyPath(directory, 'a'), 'utf8')).toStartWith('start');
      } finally {
        clearInterval(writer);
      }
    } finally {
      store.close();
      rmSync(directory, { recursive: true, force: true });
    }
  });
});

describe('Terminal history persistence boundaries', () => {
  test('propagates an unreadable durable history and retains pending output for retry', () => {
    const report = spyOn(console, 'error').mockImplementation(() => {});
    try {
      withHistory((directory) => {
        const store = new TerminalHistoryStore(directory, { memoryLimitBytes: 8 });
        store.append('workspace', 'a', 'original');
        store.append('workspace', 'b', 'bbbbbbbb');
        store.flush();
        const destination = historyPath(directory, 'a');
        const backup = `${destination}.backup`;
        renameSync(destination, backup);
        mkdirSync(destination);
        store.append('workspace', 'a', '!');
        expect(() => store.read('workspace', 'a')).toThrow();
        expect(() => store.flush()).toThrow();
        expect(readFileSync(backup, 'utf8')).toBe('original');
        rmSync(destination, { recursive: true });
        renameSync(backup, destination);
        expect(store.read('workspace', 'a')).toBe('original!');
        store.flush();
        expect(readFileSync(destination, 'utf8')).toBe('original!');
        store.close();
      });
    } finally {
      report.mockRestore();
    }
  });

  test('batches round-robin output without reloading or rewriting full histories', () => {
    withHistory((directory) => {
      const store = new TerminalHistoryStore(directory, { flushDelayMs: 60_000 });
      for (let pane = 0; pane < 14; pane++) {
        store.setActive('workspace', String(pane), true);
        store.append('workspace', String(pane), 'x'.repeat(5 * 1024 * 1024));
      }
      store.flush();
      const internals = store as unknown as {
        readEntryData(key: string): Buffer;
        writeAtomic(key: string, data: Buffer): void;
        flushKey(key: string): void;
      };
      const reads = spyOn(internals, 'readEntryData');
      const rewrites = spyOn(internals, 'writeAtomic');
      try {
        for (let round = 0; round < 5; round++) {
          for (let pane = 0; pane < 14; pane++) {
            store.append('workspace', String(pane), '!');
          }
        }
        expect(reads).not.toHaveBeenCalled();
        expect(rewrites).not.toHaveBeenCalled();
        for (let pane = 0; pane < 14; pane++) {
          const key = createHash('sha256').update(`workspace\0${pane}`).digest('hex');
          internals.flushKey(key);
          expect(statSync(historyPath(directory, String(pane))).size).toBe(5 * 1024 * 1024 + 5);
        }
        expect(reads).not.toHaveBeenCalled();
        expect(rewrites).not.toHaveBeenCalled();
        expect(cachedPayload(store)).toBe(0);
      } finally {
        reads.mockRestore();
        rewrites.mockRestore();
        store.close();
      }
      for (let pane = 0; pane < 14; pane++) {
        const tail = readFileSync(historyPath(directory, String(pane)), 'utf8');
        expect(tail.length).toBe(5 * 1024 * 1024);
        expect(tail.endsWith('!!!!!')).toBe(true);
      }
    });
  });

  test('amortizes background compaction and clamps reads before the next compaction', () => {
    withHistory((directory) => {
      const store = new TerminalHistoryStore(directory, { paneLimitBytes: 8 });
      const internals = store as unknown as { flushKey(key: string): void };
      const key = createHash('sha256').update('workspace\0a').digest('hex');
      store.append('workspace', 'a', 'original');
      store.flush();
      store.append('workspace', 'a', '!');
      internals.flushKey(key);
      expect(store.read('workspace', 'a')).toBe('riginal!');
      expect(statSync(historyPath(directory, 'a')).size).toBe(9);
      store.append('workspace', 'a', 'x'.repeat(65536));
      internals.flushKey(key);
      expect(store.read('workspace', 'a')).toBe('xxxxxxxx');
      expect(statSync(historyPath(directory, 'a')).size).toBe(8);
      store.close();
    });
  });

  test('retries partial appends at the original offset without duplicating output', () => {
    const report = spyOn(console, 'error').mockImplementation(() => {});
    try {
      withHistory((directory) => {
        const store = new TerminalHistoryStore(directory);
        store.append('workspace', 'a', 'original');
        store.flush();
        store.append('workspace', 'a', 'next');
        const write = fs.writeSync;
        let calls = 0;
        const failure = spyOn(fs, 'writeSync').mockImplementation(((
          descriptor: number,
          data: Buffer,
          offset: number,
          length: number,
          position: number,
        ) => {
          if (++calls === 1) return write(descriptor, data, offset, 1, position);
          throw new Error('Temporary disk failure');
        }) as typeof fs.writeSync);
        try {
          expect(() => store.flush()).toThrow('Temporary disk failure');
        } finally {
          failure.mockRestore();
        }
        expect(readFileSync(historyPath(directory, 'a'), 'utf8')).toBe('originaln');
        expect(store.read('workspace', 'a')).toBe('originalnext');
        store.append('workspace', 'a', '!');
        store.flush();
        expect(readFileSync(historyPath(directory, 'a'), 'utf8')).toBe('originalnext!');
        expect(cachedPayload(store)).toBe(0);
        store.close();
      });
    } finally {
      report.mockRestore();
    }
  });
});

test('compacts an incrementally grown file only after the hysteresis threshold', () => {
  withHistory((directory) => {
    const store = new TerminalHistoryStore(directory, { paneLimitBytes: 65536 });
    const key = createHash('sha256').update('workspace\0a').digest('hex');
    const internals = store as unknown as { flushKey(key: string): void };
    store.append('workspace', 'a', 'x'.repeat(65536));
    store.flush();
    store.append('workspace', 'a', 'a'.repeat(40000));
    internals.flushKey(key);
    expect(statSync(historyPath(directory, 'a')).size).toBe(105536);
    store.append('workspace', 'a', 'b'.repeat(40000));
    internals.flushKey(key);
    expect(statSync(historyPath(directory, 'a')).size).toBe(65536);
    expect(store.read('workspace', 'a')).toBe('a'.repeat(25536) + 'b'.repeat(40000));
    store.close();
  });
});
