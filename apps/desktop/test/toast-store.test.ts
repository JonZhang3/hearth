import { describe, expect, test } from 'bun:test';
import { createToastStore } from '../../../packages/ui/src/lib/toast-store';

function setup() {
  let now = 0;
  const timers = new Set<{ at: number; callback: () => void }>();
  const store = createToastStore({
    now: () => now,
    schedule: (callback, delay) => {
      const timer = { at: now + delay, callback };
      timers.add(timer);
      return () => {
        timers.delete(timer);
      };
    },
  });
  const advance = (duration: number) => {
    const end = now + duration;
    while (true) {
      const next = [...timers].sort((a, b) => a.at - b.at)[0];
      if (!next || next.at > end) break;
      now = next.at;
      timers.delete(next);
      next.callback();
    }
    now = end;
  };
  return { store, advance, timers };
}

describe('notification lifetimes', () => {
  test('retains notifications until a host mounts and preserves remaining time across relocation', () => {
    const { store, advance, timers } = setup();
    store.toast.error('Failure', { id: 'failure', description: 'Connection lost', duration: 1000 });
    advance(10000);
    expect(store.getSnapshot()).toHaveLength(1);
    const detach = store.attach();
    advance(400);
    detach();
    expect(timers.size).toBe(0);
    advance(5000);
    const detachAgain = store.attach();
    advance(599);
    expect(store.getSnapshot()).toHaveLength(1);
    advance(1);
    expect(store.getSnapshot()).toHaveLength(0);
    detachAgain();
  });

  test('updates the same ID in place, resets its duration and retains action and description', () => {
    const { store, advance } = setup();
    const detach = store.attach();
    store.toast.error('Failure', { id: 'operation', duration: 500 });
    store.toast.info('Another operation', { id: 'other', duration: Infinity });
    advance(400);
    const action = { label: 'Undo', onClick: () => {} };
    store.toast.success('Recovered', {
      id: 'operation',
      duration: 1000,
      description: 'Details',
      action,
    });
    expect(store.getSnapshot().map((record) => record.id)).toEqual(['other', 'operation']);
    expect(store.getSnapshot()[1]).toMatchObject({
      type: 'success',
      title: 'Recovered',
      description: 'Details',
      action,
    });
    advance(999);
    expect(store.getSnapshot()).toHaveLength(2);
    advance(1);
    expect(store.getSnapshot().map((record) => record.id)).toEqual(['other']);
    detach();
  });

  test('queued notifications only consume their budget while in the visible three', () => {
    const { store, advance } = setup();
    const detach = store.attach();
    store.toast('First', { id: 'first', duration: 1000 });
    advance(300);
    for (const id of ['second', 'third', 'fourth']) store.toast(id, { id, duration: 500 });
    advance(500);
    expect(store.getSnapshot().map((record) => record.id)).toEqual(['first']);
    advance(699);
    expect(store.getSnapshot()).toHaveLength(1);
    advance(1);
    expect(store.getSnapshot()).toHaveLength(0);
    detach();
  });

  test('pauses current and newly arriving notifications without resetting their budget', () => {
    const { store, advance, timers } = setup();
    const detach = store.attach();
    store.toast('First', { id: 1, duration: 1000 });
    advance(250);
    store.setPaused(true);
    store.toast('Second', { id: 2, duration: 500 });
    advance(5000);
    expect(timers.size).toBe(0);
    expect(store.getSnapshot()).toHaveLength(2);
    store.setPaused(false);
    advance(500);
    expect(store.getSnapshot().map((record) => record.id)).toEqual([1]);
    advance(250);
    expect(store.getSnapshot()).toHaveLength(0);
    detach();
  });

  test('dismisses visible and queued IDs and clears all without leaving timers', () => {
    const { store, timers } = setup();
    const detach = store.attach();
    for (const id of ['a', 'b', 'c', 'd']) store.toast(id, { id });
    store.toast.dismiss('a');
    store.toast.dismiss('c');
    store.toast.dismiss('unknown');
    expect(store.getSnapshot().map((record) => record.id)).toEqual(['d', 'b']);
    store.toast.dismiss();
    expect(store.getSnapshot()).toEqual([]);
    expect(timers.size).toBe(0);
    detach();
  });
});
