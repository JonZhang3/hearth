import { EventEmitter } from 'node:events';
import { describe, expect, test } from 'bun:test';
import { InternalProcessRegistry } from './internal-process-registry.ts';

describe('Internal process registry', () => {
  test('tracks a child until exit and supports idempotent manual release', () => {
    const registry = new InternalProcessRegistry();
    const child = Object.assign(new EventEmitter(), { pid: 42 });
    const release = registry.track(child as never);
    expect(registry.has(42)).toBe(true);
    child.emit('exit', 0);
    expect(registry.has(42)).toBe(false);
    release();
    expect(registry.has(42)).toBe(false);
  });

  test('an old exit cannot release a newer registration with the same PID', () => {
    const registry = new InternalProcessRegistry();
    const old = Object.assign(new EventEmitter(), { pid: 42 });
    const replacement = Object.assign(new EventEmitter(), { pid: 42 });
    registry.track(old as never, { label: 'old' });
    const previous = registry.list()[0]!.id;
    registry.track(replacement as never, { label: 'replacement' });
    old.emit('exit', 0);
    expect(registry.list()[0]!.label).toBe('replacement');
    expect(registry.list()[0]!.id).not.toBe(previous);
    replacement.emit('error', new Error('failed'));
    expect(registry.list()).toEqual([]);
  });
});
