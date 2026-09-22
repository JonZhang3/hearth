import { describe, expect, test } from 'bun:test';
import { mkdtempSync, rmSync } from 'node:fs';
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
