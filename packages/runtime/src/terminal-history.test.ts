import { describe, expect, spyOn, test } from 'bun:test';
import { mkdtempSync, mkdirSync, rmSync, readdirSync, readFileSync, renameSync } from 'node:fs';
import * as fs from 'node:fs';
import { createHash } from 'node:crypto';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { TerminalHistoryStore } from './terminal-history.ts';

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
