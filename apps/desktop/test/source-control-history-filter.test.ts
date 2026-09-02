import { describe, expect, test } from 'bun:test';

import { buildHistoryDateFilter } from '../src/renderer/features/source-control/source-control-history-filter';

describe('Source Control history date filters', () => {
  test('builds local inclusive day ranges and open custom bounds', () => {
    const now = new Date(2026, 7, 29, 12, 30);
    const recent = buildHistoryDateFilter('7d', '', '', now);
    expect(new Date(recent.after ?? '').getDate()).toBe(23);
    expect(recent.before).toBe(now.toISOString());

    const afterOnly = buildHistoryDateFilter('custom', '2026-08-01', '', now);
    expect(afterOnly.after).toBe(new Date('2026-08-01T00:00:00').toISOString());
    expect(afterOnly.before).toBeUndefined();

    const throughDate = buildHistoryDateFilter('custom', '', '2026-08-29', now);
    expect(throughDate.before).toBe(new Date('2026-08-30T00:00:00').toISOString());
    expect(throughDate.after).toBeUndefined();
  });
});
