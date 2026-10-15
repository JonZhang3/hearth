import type { Terminal } from '@xterm/xterm';
import { TerminalWheelThrottle } from './terminal-wheel-throttle';

/** Preserves physical wheel distance instead of damping each trackpad event. */
export class TerminalWheelDistance {
  private remainder = 0;
  private direction = 0;

  reset(): void {
    this.remainder = 0;
    this.direction = 0;
  }

  consume(
    event: Pick<WheelEvent, 'deltaY' | 'deltaMode'> & { wheelDeltaY?: number },
    cellHeight: number,
    rows: number,
  ): number {
    if (!Number.isFinite(event.deltaY) || event.deltaY === 0) return 0;
    const direction = Math.sign(event.deltaY);
    if (direction !== this.direction) this.remainder = 0;
    this.direction = direction;
    const distance =
      (Math.abs(event.deltaY) * (event.deltaMode === 2 ? rows : 1)) /
      (event.deltaMode === 0 ? Math.max(1, cellHeight) : 1);
    // Legacy wheelDeltaY also scales with pixel trackpad velocity; it cannot identify notches.
    const total = distance + this.remainder;
    this.remainder = total % 1;
    return Math.floor(total);
  }
}

interface TerminalWheelOptions {
  protectedInput?(): boolean;
  isActive?(): boolean;
  canSend?(): boolean;
  discard?(): void;
  observe?(stage: 'wheel' | 'wheel-send', count: number): void;
}

/** Encodes gestures through xterm while optionally bounding application-owned scrolling. */
export function attachTerminalWheel(
  terminal: Pick<
    Terminal,
    'attachCustomWheelEventHandler' | 'element' | 'modes' | 'rows' | 'onData'
  >,
  onInput: (data: string, transient: boolean) => void,
  options: TerminalWheelOptions = {},
): {
  reset(): void;
  dispose(): void;
} {
  const distance = new TerminalWheelDistance();
  const replayed = new WeakSet<WheelEvent>();
  let disposed = false;
  let generation = 0;
  let replayInput: { count: number; transient: boolean } | undefined;
  let latest: { event: WheelEvent; target: EventTarget } | undefined;
  const isActive = () =>
    !disposed && (options.isActive?.() ?? true) && terminal.modes.mouseTrackingMode !== 'none';
  const replay = (
    event: WheelEvent,
    target: EventTarget,
    count: number,
    protectedInput: boolean,
  ) => {
    if (!count || !isActive()) return;
    const report = new WheelEvent('wheel', {
      bubbles: true,
      cancelable: true,
      clientX: event.clientX,
      clientY: event.clientY,
      ctrlKey: event.ctrlKey,
      altKey: event.altKey,
      metaKey: event.metaKey,
      deltaMode: 1,
      deltaY: Math.sign(event.deltaY),
    });
    replayed.add(report);
    // onData is synchronous. Expand its encoded report without per-row DOM dispatch.
    replayInput = { count, transient: protectedInput };
    options.observe?.('wheel-send', count);
    try {
      target.dispatchEvent(report);
    } finally {
      replayInput = undefined;
    }
  };
  const throttle = new TerminalWheelThrottle({
    canSend: () => isActive() && !!options.protectedInput?.() && (options.canSend?.() ?? true),
    send: (count) => {
      if (latest) replay(latest.event, latest.target, count, true);
    },
    discard: () => options.discard?.(),
  });
  const reset = () => {
    generation++;
    distance.reset();
    throttle.reset();
    latest = undefined;
  };
  const input = terminal.onData((data) => {
    // Non-wheel input supersedes unsent scrolling; replay state stays internal.
    if (!replayInput) reset();
    onInput(data.repeat(replayInput?.count ?? 1), replayInput?.transient ?? false);
  });
  terminal.element?.addEventListener('pointerdown', reset, true);
  terminal.element?.addEventListener('keydown', reset, true);
  terminal.attachCustomWheelEventHandler((event) => {
    if (replayed.has(event)) return true;
    if (!isActive() || event.shiftKey) {
      reset();
      return true;
    }
    const screen = terminal.element?.querySelector('.xterm-screen');
    const height = screen?.getBoundingClientRect().height;
    const target = event.currentTarget ?? terminal.element;
    if (!height || !target || terminal.rows <= 0) return true;
    const count = distance.consume(event, height / terminal.rows, terminal.rows);
    options.observe?.('wheel', count);
    const currentGeneration = generation;
    // Leave xterm's original handler before replaying its discrete input protocol.
    queueMicrotask(() => {
      if (currentGeneration !== generation || !isActive()) return;
      if (options.protectedInput?.()) {
        latest = { event, target };
        throttle.offer(count, Math.sign(event.deltaY));
      } else replay(event, target, count, false);
    });
    return false;
  });
  return {
    reset,
    dispose: () => {
      disposed = true;
      input.dispose();
      reset();
      terminal.element?.removeEventListener('pointerdown', reset, true);
      terminal.element?.removeEventListener('keydown', reset, true);
    },
  };
}
