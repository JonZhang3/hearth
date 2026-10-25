import { useHostEnvironment } from '@hearth/ui/lib/host-environment';
import { useEffect, useRef, type ReactNode } from 'react';
import { AnimatePresence, motion, useIsPresent, useReducedMotion } from 'motion/react';
import { EASE_DISMISS, EASE_OUT, MOTION_MS } from '@hearth/ui/lib/ease';

/** Keys the transition from the surface actually rendered, not from state retained behind it. */
export function chatComposerSurfaceKey({
  threadId,
  writerBlocked,
  pendingRequestId,
  actionablePlanId,
  showingPlanDecision,
}: {
  threadId: string;
  writerBlocked: boolean;
  pendingRequestId?: string;
  actionablePlanId?: string;
  showingPlanDecision: boolean;
}): string {
  const surface = writerBlocked
    ? 'writer-blocked'
    : (pendingRequestId ??
      (showingPlanDecision && actionablePlanId ? actionablePlanId : 'composer'));
  return `${threadId}:${surface}`;
}

/** Removes outgoing controls from interaction before the next surface enters. */
function ComposerSurface({ children }: { children: ReactNode }) {
  const { document } = useHostEnvironment();
  const present = useIsPresent();
  const reduce = useReducedMotion();
  const root = useRef<HTMLDivElement>(null);
  const focused = useRef(false);
  const focus = () => {
    if (!present || focused.current) return;
    focused.current = true;
    // Layout animations must not steal the caret or a native text selection after editing.
    const control =
      root.current?.querySelector<HTMLElement>(
        '[contenteditable="true"], input:not(:disabled), textarea:not(:disabled)',
      ) ?? root.current?.querySelector<HTMLElement>('button:not(:disabled)');
    control?.focus({ preventScroll: true });
  };
  useEffect(() => {
    if (!present && root.current?.contains(document.activeElement))
      (document.activeElement as HTMLElement)?.blur();
    if (reduce && present) focus();
  }, [present, reduce]);
  return (
    <motion.div
      ref={root}
      inert={!present}
      aria-hidden={!present || undefined}
      initial={reduce ? false : { opacity: 0, y: 12 }}
      animate={{ opacity: 1, y: 0 }}
      exit={{
        opacity: 0,
        y: reduce ? 0 : 12,
        transition: { duration: reduce ? 0 : MOTION_MS.base / 1000, ease: EASE_DISMISS },
      }}
      transition={{ duration: reduce ? 0 : MOTION_MS.slow / 1000, ease: EASE_OUT }}
      onAnimationComplete={focus}
      className="min-w-0"
      data-composer-surface
    >
      {children}
    </motion.div>
  );
}

/** Sequences request and draft surfaces so they never overlap visually or accept input together. */
export function ChatComposerTransition({
  surfaceKey,
  children,
}: {
  surfaceKey: string;
  children: ReactNode;
}) {
  return (
    <AnimatePresence mode="wait" initial={false}>
      <ComposerSurface key={surfaceKey}>{children}</ComposerSurface>
    </AnimatePresence>
  );
}
