import { SCROLLBAR_IDLE_DELAY_MS } from './scrollbar-state';

type ScrollbarClock = Pick<Window, 'performance' | 'setTimeout' | 'clearTimeout'>;

/** Tracks activity without rewriting DOM attributes or replacing timers on every scroll event. */
export function createScrollbarActivity(clock: ScrollbarClock = window) {
  const deadlines = new Map<HTMLElement, number>();
  let timer: number | undefined;

  /** Clears expired or detached surfaces and schedules only the next outstanding deadline. */
  const expire = (): void => {
    timer = undefined;
    const now = clock.performance.now();
    let nextDeadline = Infinity;
    for (const [target, deadline] of deadlines) {
      if (!target.isConnected || deadline <= now) {
        delete target.dataset.scrollbarActive;
        deadlines.delete(target);
      } else nextDeadline = Math.min(nextDeadline, deadline);
    }
    if (Number.isFinite(nextDeadline))
      timer = clock.setTimeout(expire, Math.max(0, nextDeadline - now));
  };

  return {
    /** Mutates only the entering surface; repeated activity updates its in-memory deadline. */
    mark(target: HTMLElement): void {
      if (!target.isConnected) return;
      if (!deadlines.has(target)) target.dataset.scrollbarActive = 'true';
      deadlines.set(target, clock.performance.now() + SCROLLBAR_IDLE_DELAY_MS);
      if (timer === undefined) timer = clock.setTimeout(expire, SCROLLBAR_IDLE_DELAY_MS);
    },
    /** Releases the timer and all activity attributes when a surface or policy is removed. */
    dispose(): void {
      if (timer !== undefined) clock.clearTimeout(timer);
      timer = undefined;
      for (const target of deadlines.keys()) delete target.dataset.scrollbarActive;
      deadlines.clear();
    },
  };
}

/** Delegates native scrolling once; custom editors own their own activity and drag lifecycles. */
export function installNativeScrollbarActivity(doc: Document = document): () => void {
  const activity = createScrollbarActivity();
  const HtmlElement = doc.defaultView?.HTMLElement ?? HTMLElement;
  const onScroll = (event: Event): void => {
    const target =
      event.target instanceof HtmlElement
        ? event.target
        : event.target === doc && doc.scrollingElement instanceof HtmlElement
          ? doc.scrollingElement
          : null;
    if (
      !target ||
      target.closest('.no-scrollbar, .scrollbar-hide, .terminal-host, .file-monaco-editor-host')
    )
      return;
    activity.mark(target);
  };
  doc.addEventListener('scroll', onScroll, { capture: true, passive: true });
  return () => {
    doc.removeEventListener('scroll', onScroll, true);
    activity.dispose();
  };
}
