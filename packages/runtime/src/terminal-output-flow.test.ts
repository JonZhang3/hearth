import { describe, expect, test } from 'bun:test';
import {
  TerminalSessionIdSchema,
  type TerminalDataEvent,
  type TerminalSnapshotRequiredEvent,
} from '@hearth/contracts';
import { TerminalOutputFlow } from './terminal-output-flow';

describe('terminal output flow', () => {
  test('holds output above the in-flight credit until cumulative ACK advances', () => {
    const published: TerminalDataEvent[] = [];
    const flow = new TerminalOutputFlow({
      sessionId: TerminalSessionIdSchema.parse('session-1'),
      publishData: (event) => published.push(event),
      requireSnapshot: () => {},
      pauseProducer: () => {},
      resumeProducer: () => {},
    });
    flow.ingest('a'.repeat(5 * 64 * 1024));
    expect(published).toHaveLength(4);
    flow.acknowledge(4, 4 * 64 * 1024);
    expect(published).toHaveLength(5);
    expect(published.map(({ sequence }) => sequence)).toEqual([1, 2, 3, 4, 5]);
  });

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

  test('resumes the existing flow without a snapshot when no output arrived while hidden', () => {
    const published: TerminalDataEvent[] = [];
    const snapshots: TerminalSnapshotRequiredEvent[] = [];
    const flow = new TerminalOutputFlow({
      sessionId: TerminalSessionIdSchema.parse('session-1'),
      publishData: (event) => published.push(event),
      requireSnapshot: (event) => snapshots.push(event),
      pauseProducer: () => {},
      resumeProducer: () => {},
    });
    flow.ingest('a'.repeat(5 * 64 * 1024));
    expect(published).toHaveLength(4);

    flow.setVisibility(false);
    flow.setVisibility(true);

    expect(snapshots).toHaveLength(0);
    flow.acknowledge(4, 4 * 64 * 1024);
    expect(published.map(({ sequence }) => sequence)).toEqual([1, 2, 3, 4, 5]);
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

  test('pauses for output reserved ahead of asynchronous model writes', () => {
    let pauses = 0;
    let resumes = 0;
    const flow = new TerminalOutputFlow({
      sessionId: TerminalSessionIdSchema.parse('session-1'),
      publishData: () => {},
      requireSnapshot: () => {},
      pauseProducer: () => {
        pauses += 1;
      },
      resumeProducer: () => {
        resumes += 1;
      },
    });
    const reservation = flow.reserve('a'.repeat(1024 * 1024));

    expect(pauses).toBe(1);
    flow.clear();
    expect(resumes).toBe(0);
    flow.release(reservation);
    expect(resumes).toBe(1);
  });

  test('publishes reserved output only when its ordered model mutation commits', () => {
    const published: TerminalDataEvent[] = [];
    const flow = new TerminalOutputFlow({
      sessionId: TerminalSessionIdSchema.parse('session-1'),
      publishData: (event) => published.push(event),
      requireSnapshot: () => {},
      pauseProducer: () => {},
      resumeProducer: () => {},
    });
    const reservation = flow.reserve('queued');
    expect(published).toEqual([]);

    flow.commit('queued', reservation);
    expect(published.map(({ data, sequence }) => ({ data, sequence }))).toEqual([
      { data: 'queued', sequence: 1 },
    ]);
  });
});
