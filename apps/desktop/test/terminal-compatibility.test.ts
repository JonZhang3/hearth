import { expect, test } from 'bun:test';

import {
  shouldAttachTerminalWebgl,
  presentTerminalSurface,
  watchTerminalContextLoss,
  unsupportedTerminalCapabilityResponse,
} from '../src/renderer/features/terminal/terminal-compatibility';

test('rejects unsupported XTGETTCAP queries with the original capability payload', () => {
  expect(unsupportedTerminalCapabilityResponse('4d73')).toBe('\x1bP0+r4d73\x1b\\');
});

test('attempts GPU rendering on desktop platforms with runtime fallback', () => {
  expect(shouldAttachTerminalWebgl('darwin')).toBeTrue();
  expect(shouldAttachTerminalWebgl('linux')).toBeTrue();
  expect(shouldAttachTerminalWebgl('win32')).toBeTrue();
});

test('visible reveal flushes a parked renderer resize before repainting', () => {
  const order: string[] = [];
  const service = {
    _isPaused: true,
    _needsFullRefresh: true,
    _pausedResizeTask: {
      flush() {
        order.push('resize');
      },
    },
  };
  const terminal = {
    rows: 24,
    _core: { _renderService: service },
    refresh() {
      order.push('refresh');
    },
  };
  presentTerminalSurface(terminal);
  expect(service._isPaused).toBe(false);
  expect(service._needsFullRefresh).toBe(false);
  expect(order).toEqual(['resize', 'refresh']);
});

test('native context loss is deferred until the event handler finishes and cancelled on teardown', async () => {
  const target = new EventTarget();
  let losses = 0;
  const unwatch = watchTerminalContextLoss(target as HTMLElement, () => losses++);
  target.dispatchEvent(new Event('webglcontextlost'));
  expect(losses).toBe(0);
  await Promise.resolve();
  expect(losses).toBe(1);
  target.dispatchEvent(new Event('webglcontextlost'));
  unwatch();
  await Promise.resolve();
  expect(losses).toBe(1);
});
