import { type TerminalDataEvent, type TerminalSnapshotRequiredEvent } from '@hearth/contracts';
import { describe, expect, test } from 'bun:test';
import { TerminalSessionIdSchema } from '@hearth/contracts';
import { TerminalOutputFlow } from './terminal-output-flow';

describe('terminal output flow', () => {
  test('suppresses hidden output and requires a snapshot when visible again', () => {
    const published: TerminalDataEvent[] = [];
    const snapshots: TerminalSnapshotRequiredEvent[] = [];
    const flow = new TerminalOutputFlow({
      sessionId: TerminalSessionIdSchema.parse('session-1'),
      publishData: (event) => published.push(event),
      requireSnapshot: (event) => snapshots.push(event),
      pauseProducer: () => {},
      resumeProducer: () => {},
    });
    flow.setVisibility(false);
    flow.ingest('hidden');
    expect(published).toHaveLength(0);
    flow.setVisibility(true);
    expect(snapshots[0]?.reason).toBe('became-visible');
    expect(snapshots[0]?.latestSequence).toBe(1);
  });

  test('cumulative snapshot ACK discards queued output through the snapshot sequence', () => {
    const published: TerminalDataEvent[] = [];
    const flow = new TerminalOutputFlow({
      sessionId: TerminalSessionIdSchema.parse('session-1'),
      publishData: (event) => published.push(event),
      requireSnapshot: () => {},
      pauseProducer: () => {},
      resumeProducer: () => {},
    });
    flow.ingest('a'.repeat(6 * 64 * 1024));
    expect(published).toHaveLength(4);
    flow.acknowledge(6, 0);
    flow.ingest('next');
    expect(published.at(-1)?.sequence).toBe(7);
  });

  test('clear discards emitted credit while retaining monotonic sequences', () => {
    const published: TerminalDataEvent[] = [];
    const flow = new TerminalOutputFlow({
      sessionId: TerminalSessionIdSchema.parse('session-1'),
      publishData: (event) => published.push(event),
      requireSnapshot: () => {},
      pauseProducer: () => {},
      resumeProducer: () => {},
    });
    flow.ingest('before');
    expect(flow.clear()).toBe(1);
    flow.ingest('after');
    expect(published.at(-1)?.sequence).toBe(2);
  });
});
