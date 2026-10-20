import { expect, test } from 'bun:test';
import type { DetachedHeaderRegions } from '@hearth/contracts';
import { observeHeaderRegions } from '../src/renderer/features/detached-tabs/observe-header-regions';

test('Header follows its own window resize even when the opener does not render', () => {
  let width = 680;
  let disconnected = false;
  const observed: unknown[] = [];
  const host = new EventTarget();
  let notifyResize: () => void;
  Object.assign(host, {
    ResizeObserver: class {
      constructor(callback: () => void) {
        notifyResize = callback;
      }
      observe(element: unknown) {
        observed.push(element);
      }
      disconnect() {
        disconnected = true;
      }
    },
  });
  const button = { getBoundingClientRect: () => ({ x: width - 48, y: 10, width: 32, height: 32 }) };
  const header = {
    ownerDocument: { defaultView: host },
    getBoundingClientRect: () => ({ x: 0, y: 0, width, height: 52 }),
    querySelectorAll: () => [button],
  } as unknown as HTMLElement;
  const updates: DetachedHeaderRegions[] = [];
  const stop = observeHeaderRegions(header, (regions) => updates.push(regions));
  expect(observed).toEqual([header, button]);
  expect(updates.at(-1)?.bounds.width).toBe(680);
  width = 2048;
  host.dispatchEvent(new Event('resize'));
  expect(updates.at(-1)).toEqual({
    bounds: { x: 0, y: 0, width: 2048, height: 52 },
    excluded: [{ x: 2000, y: 10, width: 32, height: 32 }],
  });
  width = 440;
  notifyResize!();
  expect(updates.at(-1)?.bounds.width).toBe(440);
  stop();
  expect(disconnected).toBe(true);
  const count = updates.length;
  host.dispatchEvent(new Event('resize'));
  expect(updates.length).toBe(count);
});
