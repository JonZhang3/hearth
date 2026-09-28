import { expect, test } from 'bun:test';

import { presentTerminalViewport } from '../src/renderer/features/terminal/terminal-viewport-present';

function terminal(options: {
  buffer?: 'normal' | 'alternate';
  paused?: boolean;
  synchronizedOutput?: boolean;
}) {
  const refreshes: Array<[number, number, boolean?]> = [];
  const directRenders: Array<[number, number]> = [];
  let resizeFlushes = 0;
  const value = {
    rows: 24,
    buffer: { active: { type: options.buffer ?? 'normal' } },
    refresh(start: number, end: number) {
      refreshes.push([start, end]);
    },
    _core: {
      coreService: { decPrivateModes: { synchronizedOutput: options.synchronizedOutput } },
      _renderService: {
        _isPaused: options.paused,
        _needsFullRefresh: options.paused,
        _pausedResizeTask: { flush: () => resizeFlushes++ },
        _renderer: {
          value: {
            renderRows(start: number, end: number) {
              directRenders.push([start, end]);
            },
          },
        },
        refreshRows(start: number, end: number, sync?: boolean) {
          refreshes.push([start, end, sync]);
        },
      },
    },
  };
  return { value, refreshes, directRenders, resizeFlushes: () => resizeFlushes };
}

test('synchronously presents parsed alternate-screen output', () => {
  const view = terminal({ buffer: 'alternate' });

  expect(presentTerminalViewport(view.value)).toBeTrue();
  expect(view.refreshes).toEqual([[0, 23, true]]);
});

test('releases a paused renderer and its deferred resize before presenting', () => {
  const view = terminal({ paused: true });

  expect(presentTerminalViewport(view.value)).toBeTrue();
  expect(view.value._core._renderService._isPaused).toBeFalse();
  expect(view.value._core._renderService._needsFullRefresh).toBeFalse();
  expect(view.resizeFlushes()).toBe(1);
  expect(view.refreshes).toEqual([[0, 23, true]]);
});

test('preserves an ordinary synchronized-output frame through RenderService', () => {
  const view = terminal({ buffer: 'alternate', paused: true, synchronizedOutput: true });

  expect(presentTerminalViewport(view.value)).toBeTrue();
  expect(view.value._core._renderService._isPaused).toBeFalse();
  expect(view.refreshes).toEqual([[0, 23, true]]);
  expect(view.directRenders).toEqual([]);
});

test('presents a newly revealed TUI even while synchronized output is held', () => {
  const view = terminal({ buffer: 'alternate', paused: true, synchronizedOutput: true });

  expect(presentTerminalViewport(view.value, { force: true })).toBeTrue();
  expect(view.value._core._renderService._isPaused).toBeFalse();
  expect(view.refreshes).toEqual([]);
  expect(view.directRenders).toEqual([[0, 23]]);
});

test('skips ordinary normal-buffer output unless a surface present is requested', () => {
  const view = terminal({});

  expect(presentTerminalViewport(view.value)).toBeFalse();
  expect(presentTerminalViewport(view.value, { force: true })).toBeTrue();
  expect(view.refreshes).toEqual([[0, 23, true]]);
});
