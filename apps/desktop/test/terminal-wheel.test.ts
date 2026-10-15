import { describe, expect, test } from 'bun:test';
import {
  attachTerminalWheel,
  TerminalWheelDistance,
} from '../src/renderer/features/terminal/terminal-wheel';

describe('Terminal TUI wheel distance', () => {
  test('accumulates small trackpad deltas without damping or losing multi-row distance', () => {
    const distance = new TerminalWheelDistance();
    expect(distance.consume({ deltaY: 8, deltaMode: 0 }, 16, 24)).toBe(0);
    expect(distance.consume({ deltaY: 8, deltaMode: 0 }, 16, 24)).toBe(1);
    expect(distance.consume({ deltaY: 160, deltaMode: 0 }, 16, 24)).toBe(10);
  });
  test('reversing direction discards the old fractional distance', () => {
    const distance = new TerminalWheelDistance();
    distance.consume({ deltaY: 12, deltaMode: 0 }, 16, 24);
    expect(distance.consume({ deltaY: -4, deltaMode: 0 }, 16, 24)).toBe(0);
    expect(distance.consume({ deltaY: -12, deltaMode: 0 }, 16, 24)).toBe(1);
  });
  test('respects line, page, font metrics, and reset', () => {
    const distance = new TerminalWheelDistance();
    expect(distance.consume({ deltaY: 3, deltaMode: 1 }, 20, 24)).toBe(3);
    expect(distance.consume({ deltaY: 1, deltaMode: 2 }, 20, 24)).toBe(24);
    expect(distance.consume({ deltaY: 10, deltaMode: 0 }, 20, 24)).toBe(0);
    distance.reset();
    expect(distance.consume({ deltaY: 10, deltaMode: 0 }, 20, 24)).toBe(0);
  });
  test('leaves ordinary scrollback and Shift gestures to xterm', () => {
    let handler!: (event: WheelEvent) => boolean;
    const modes = { mouseTrackingMode: 'none' as 'none' | 'vt200' };
    const wheel = attachTerminalWheel(
      {
        onData: () => ({ dispose() {} }),
        rows: 24,
        element: undefined,
        modes: modes as never,
        attachCustomWheelEventHandler: (value) => {
          handler = value;
        },
      },
      () => {},
    );
    expect(handler({ deltaY: 16, shiftKey: false } as WheelEvent)).toBe(true);
    modes.mouseTrackingMode = 'vt200';
    expect(handler({ deltaY: 16, shiftKey: true } as WheelEvent)).toBe(true);
    wheel.dispose();
    expect(handler({ deltaY: 16 } as WheelEvent)).toBe(true);
  });
});

describe('Terminal wheel report batching', () => {
  test('preserves accelerated pixel distance even when legacy wheelDeltaY is large', () => {
    const distance = new TerminalWheelDistance();
    expect(distance.consume({ deltaY: 1280, deltaMode: 0, wheelDeltaY: -3840 }, 16, 30)).toBe(80);
    expect(distance.consume({ deltaY: -1280, deltaMode: 0, wheelDeltaY: 3840 }, 16, 30)).toBe(80);
  });

  test('encodes once per gesture and preserves direction, coordinates, modifiers, and report order', async () => {
    const original = globalThis.WheelEvent;
    globalThis.WheelEvent = class {
      constructor(_type: string, init: WheelEventInit) {
        Object.assign(this, init);
      }
    } as typeof WheelEvent;
    try {
      let handler!: (event: WheelEvent) => boolean;
      let emitInput!: (data: string) => void;
      const events: WheelEvent[] = [];
      const writes: string[] = [];
      const target = {
        addEventListener() {},
        removeEventListener() {},
        dispatchEvent: (event: WheelEvent) => {
          expect(handler(event)).toBe(true);
          events.push(event);
          emitInput(event.deltaY > 0 ? 'down' : 'up');
        },
        querySelector: () => ({ getBoundingClientRect: () => ({ height: 480 }) }),
      };
      const wheel = attachTerminalWheel(
        {
          onData: (listener) => {
            emitInput = listener;
            return { dispose() {} };
          },
          rows: 30,
          element: target as never,
          modes: { mouseTrackingMode: 'vt200' } as never,
          attachCustomWheelEventHandler: (value) => {
            handler = value;
          },
        },
        (data, transient) => {
          expect(transient).toBe(false);
          writes.push(data);
        },
      );
      const gesture = {
        deltaY: 1280,
        deltaMode: 0,
        clientX: 42,
        clientY: 64,
        ctrlKey: true,
        altKey: true,
        metaKey: true,
      } as WheelEvent;
      expect(handler(gesture)).toBe(false);
      expect(handler({ ...gesture, deltaY: -32 })).toBe(false);
      await Promise.resolve();
      expect(events).toHaveLength(2);
      expect(events[0]).toMatchObject({
        clientX: 42,
        clientY: 64,
        ctrlKey: true,
        altKey: true,
        metaKey: true,
        deltaMode: 1,
        deltaY: 1,
      });
      expect(writes).toEqual(['down'.repeat(80), 'up'.repeat(2)]);
      emitInput('keyboard');
      expect(writes.at(-1)).toBe('keyboard');
      handler(gesture);
      wheel.dispose();
      await Promise.resolve();
      expect(events).toHaveLength(2);
    } finally {
      globalThis.WheelEvent = original;
    }
  });
});

test('protected wheel work is cancelled by keyboard, hidden state, and disposal', async () => {
  const original = globalThis.WheelEvent;
  globalThis.WheelEvent = class {
    constructor(_type: string, init: WheelEventInit) {
      Object.assign(this, init);
    }
  } as typeof WheelEvent;
  try {
    let handler!: (event: WheelEvent) => boolean;
    let active = true;
    let emitInput!: (data: string) => void;
    let inputDisposed = false;
    const listeners = new Map<string, () => void>();
    const writes: string[] = [];
    const target = {
      addEventListener(type: string, callback: () => void) {
        listeners.set(type, callback);
      },
      removeEventListener(type: string) {
        listeners.delete(type);
      },
      dispatchEvent(event: WheelEvent) {
        expect(handler(event)).toBe(true);
        emitInput('x');
      },
      querySelector: () => ({ getBoundingClientRect: () => ({ height: 480 }) }),
    };
    const wheel = attachTerminalWheel(
      {
        onData: (listener) => {
          emitInput = listener;
          return {
            dispose() {
              inputDisposed = true;
            },
          };
        },
        rows: 30,
        element: target as never,
        modes: { mouseTrackingMode: 'vt200' } as never,
        attachCustomWheelEventHandler(value) {
          handler = value;
        },
      },
      (data, transient) => {
        expect(transient).toBe(data !== 'typing');
        writes.push(data);
      },
      { protectedInput: () => true, isActive: () => active },
    );
    const gesture = { deltaY: 32, deltaMode: 0 } as WheelEvent;
    handler(gesture);
    listeners.get('keydown')!();
    await Promise.resolve();
    expect(writes).toEqual([]);
    handler(gesture);
    await Promise.resolve();
    expect(writes).toEqual(['xx']);
    handler({ ...gesture, deltaY: 1280 });
    await Promise.resolve();
    active = false;
    wheel.reset();
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(writes).toEqual(['xx']);
    active = true;
    handler({ ...gesture, deltaY: 1280 });
    await Promise.resolve();
    emitInput('typing');
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(writes).toEqual(['xx', 'x'.repeat(8), 'typing']);
    wheel.dispose();
    expect(listeners.size).toBe(0);
    expect(inputDisposed).toBe(true);
  } finally {
    globalThis.WheelEvent = original;
  }
});
