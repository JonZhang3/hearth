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
});
