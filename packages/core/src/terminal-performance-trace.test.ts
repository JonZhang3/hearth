import { expect, test } from 'bun:test';
import { TerminalPerformanceTrace } from './terminal-performance-trace';

test('diagnostics are bounded, content-free, and identify their clock stream', () => {
  const logs: string[] = [];
  const trace = new TerminalPerformanceTrace('runtime', (value) => logs.push(value));
  const fields = { sequence: 12, data: 'private transcript', environment: 'secret' };
  for (let i = 0; i < 1100; i++) trace.record('parsed', fields);
  trace.flush();
  const result = JSON.parse(logs[0]!);
  expect(result.records).toHaveLength(1024);
  expect(result.dropped).toBe(76);
  expect(result.streamId).toBeString();
  expect(result.records[0].sequence).toBe(12);
  expect(logs[0]).not.toContain('private transcript');
  expect(logs[0]).not.toContain('secret');
  trace.flush();
  expect(logs).toHaveLength(1);
});
