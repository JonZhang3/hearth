import { describe, expect, test } from 'bun:test';

import {
  chatComposerLayout,
  observeComposerSize,
} from '../src/renderer/features/chat/chat-composer-layout';

describe('chat Composer layout', () => {
  test('keeps the full footer when enough width is available', () => {
    expect(chatComposerLayout(780)).toEqual({ compactControls: false });
  });

  test('moves mode controls into the overflow menu below 620px', () => {
    expect(chatComposerLayout(619)).toEqual({ compactControls: true });
  });

  test('keeps mode controls compact below 420px', () => {
    expect(chatComposerLayout(419)).toEqual({ compactControls: true });
  });
});

test('Composer observes its current host and responds immediately to native resize', () => {
  const listeners = new Map<string, () => void>();
  let observed: unknown;
  let disconnected = false;
  let notifyResize!: () => void;
  class HostObserver {
    constructor(callback: () => void) {
      notifyResize = callback;
    }
    observe(element: unknown) {
      observed = element;
    }
    disconnect() {
      disconnected = true;
    }
  }
  const host = {
    ResizeObserver: HostObserver,
    addEventListener: (name: string, callback: () => void) => listeners.set(name, callback),
    removeEventListener: (name: string) => listeners.delete(name),
  };
  const composer = {
    ownerDocument: { defaultView: host },
    clientWidth: 780,
    clientHeight: 120,
  };
  const sizes: number[][] = [];
  const stop = observeComposerSize(composer as unknown as HTMLElement, (width, height) =>
    sizes.push([width, height]),
  );
  expect(observed).toBe(composer);
  expect(sizes).toEqual([[780, 120]]);
  composer.clientWidth = 390;
  listeners.get('resize')!();
  expect(sizes.at(-1)).toEqual([390, 120]);
  composer.clientWidth = 900;
  composer.clientHeight = 160;
  notifyResize();
  expect(sizes.at(-1)).toEqual([900, 160]);
  stop();
  expect(disconnected).toBe(true);
  expect(listeners.size).toBe(0);
});
