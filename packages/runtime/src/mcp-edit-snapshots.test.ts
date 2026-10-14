import { expect, test } from 'bun:test';
import { McpEditSnapshots } from './mcp-edit-snapshots.ts';

test('editor snapshots bound payload retention and stop expiry work when empty', async () => {
  const snapshots = new McpEditSnapshots<{ secret: string }>(30, 2);
  const timer = () => (snapshots as unknown as { timer?: unknown }).timer;
  try {
    snapshots.set('oldest', { secret: 'old' });
    snapshots.set('second', { secret: 'second' });
    snapshots.set('third', { secret: 'third' });
    expect(snapshots.get('oldest')).toBeUndefined();
    expect([...snapshots.entries()].map(([id]) => id)).toEqual(['second', 'third']);
    snapshots.delete('second');
    snapshots.delete('second');
    expect(snapshots.get('third')).toEqual({ secret: 'third' });
    await Bun.sleep(50);
    expect([...snapshots.entries()]).toEqual([]);
    expect(timer()).toBeUndefined();
    snapshots.set('cancel', { secret: 'cancel' });
    snapshots.delete('cancel');
    expect(timer()).toBeUndefined();
    snapshots.set('close', { secret: 'close' });
    snapshots.clear();
    expect(snapshots.get('close')).toBeUndefined();
    expect(timer()).toBeUndefined();
  } finally {
    snapshots.clear();
  }
});
