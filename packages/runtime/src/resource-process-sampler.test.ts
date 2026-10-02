import { describe, expect, test } from 'bun:test';
import {
  parseLinuxProcessStat,
  parseProcessCpuTime,
  parseUnixProcessSamples,
  parseWindowsProcessSamples,
} from './resource-process-sampler.ts';

describe('Process sampling parsers', () => {
  test('preserves sub-second Linux CPU ticks, page sizes, and names containing parentheses', () => {
    const fields = Array(22).fill('0');
    fields[0] = 'S';
    fields[1] = '1';
    fields[11] = '3';
    fields[12] = '2';
    fields[19] = '123456';
    fields[21] = '10';
    const stat = `42 (worker (io)) ${fields.join(' ')}`;
    expect(parseLinuxProcessStat(stat, 100, 4096)).toMatchObject({
      pid: 42,
      parentPid: 1,
      name: 'worker (io)',
      startedAt: '123456',
      cpuMs: 50,
      memory: 40960,
    });
    expect(parseLinuxProcessStat(stat, 1000, 65536)?.memory).toBe(655360);
    expect(parseLinuxProcessStat('malformed', 100, 4096)).toBeUndefined();
  });
  test('parses macOS and Linux cumulative CPU formats without lifetime percentages', () => {
    expect(parseProcessCpuTime('0:03.25')).toBe(3250);
    expect(parseProcessCpuTime('01:02:03')).toBe(3723000);
    expect(parseProcessCpuTime('2-01:02:03')).toBe(176523000);
    expect(parseProcessCpuTime('245:12.33')).toBe(14712330);
    expect(parseProcessCpuTime('nan')).toBeNull();
    expect(parseProcessCpuTime('1:99')).toBeNull();
  });
  test('parses RSS in KiB, stable birth identities, and executable names with spaces', () => {
    const rows = parseUnixProcessSamples(
      ' 42 1 0:03.25 2048 Fri Oct  2 19:54:20 2026 /Applications/My App/helper\n43 42 01:02:03 10 Fri Oct  2 19:54:21 2026 node\nmalformed\n0 0 ? ? ? kernel',
    );
    expect(rows).toHaveLength(2);
    expect(rows[0]).toMatchObject({
      pid: 42,
      parentPid: 1,
      cpuMs: 3250,
      memory: 2097152,
      name: 'helper',
      startedAt: 'Fri Oct 2 19:54:20 2026',
    });
    expect(rows[1]!.name).toBe('node');
  });
  test('preserves unavailable metrics rather than converting them to zero', () => {
    const rows = parseUnixProcessSamples('42 1 ? ? Fri Oct  2 19:54:20 2026 node');
    expect(rows[0]!.cpuMs).toBeNull();
    expect(rows[0]!.memory).toBeNull();
  });
  test('parses Windows working set bytes, 100ns CPU ticks, and creation identity', () => {
    const rows = parseWindowsProcessSamples(
      '42\t1\t2097152\t10000000\t20000000\t639265964600000000\tnode.exe\r\n43\t1\t0\t\t\t639265964610000000\thelper.exe\n0\t0\t0\t0\t0\t\tIdle\ninvalid',
    );
    expect(rows).toHaveLength(2);
    expect(rows[0]).toMatchObject({
      pid: 42,
      memory: 2097152,
      cpuMs: 3000,
      name: 'node.exe',
      startedAt: '639265964600000000',
    });
    expect(rows[1]!.cpuMs).toBeNull();
    expect(rows[1]!.memory).toBe(0);
  });
});
