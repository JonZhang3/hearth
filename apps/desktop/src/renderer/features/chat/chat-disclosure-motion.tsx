import { AnimatePresence, motion, useReducedMotion } from 'motion/react';
import type { ReactNode } from 'react';
import { EASE_OUT, MOTION_MS } from '@hearth/ui/lib/ease';
import { cn } from '@hearth/ui/lib/utils';

export const CHAT_DISCLOSURE_ENTER_DURATION_MS = MOTION_MS.slow;
export const CHAT_DISCLOSURE_ENTER_OPACITY_DURATION_MS = CHAT_DISCLOSURE_ENTER_DURATION_MS;
export const CHAT_DISCLOSURE_EXIT_DURATION_MS = MOTION_MS.base;
export const CHAT_DISCLOSURE_EXIT_OPACITY_DURATION_MS = CHAT_DISCLOSURE_EXIT_DURATION_MS;

// Height is animated on Motion's JS clock; keep opacity and movement on the same frame.
const synchronizeLayoutFrame = () => {};

/** Keeps compact disclosure content mounted through a visible enter and exit transition. */
export function ChatDisclosureMotion({
  open,
  className,
  children,
}: {
  open: boolean;
  className?: string;
  children: ReactNode;
}) {
  const reduceMotion = useReducedMotion() ?? false;
  return (
    <AnimatePresence initial={false}>
      {open ? (
        <motion.div
          key="content"
          onUpdate={synchronizeLayoutFrame}
          initial={reduceMotion ? { opacity: 1 } : { height: 0, opacity: 0, y: -4 }}
          animate={{ height: 'auto', opacity: 1, y: 0 }}
          exit={
            reduceMotion
              ? { height: 0, opacity: 0 }
              : {
                  height: 0,
                  opacity: 0,
                  y: -2,
                  transition: {
                    height: { duration: CHAT_DISCLOSURE_EXIT_DURATION_MS / 1_000, ease: EASE_OUT },
                    opacity: {
                      duration: CHAT_DISCLOSURE_EXIT_OPACITY_DURATION_MS / 1_000,
                      ease: EASE_OUT,
                    },
                    y: { duration: CHAT_DISCLOSURE_EXIT_DURATION_MS / 1_000, ease: EASE_OUT },
                  },
                }
          }
          transition={
            reduceMotion
              ? { duration: 0 }
              : {
                  height: { duration: CHAT_DISCLOSURE_ENTER_DURATION_MS / 1_000, ease: EASE_OUT },
                  opacity: {
                    duration: CHAT_DISCLOSURE_ENTER_OPACITY_DURATION_MS / 1_000,
                    ease: EASE_OUT,
                  },
                  y: { duration: CHAT_DISCLOSURE_ENTER_DURATION_MS / 1_000, ease: EASE_OUT },
                }
          }
          className={cn('overflow-hidden', className)}
        >
          {children}
        </motion.div>
      ) : null}
    </AnimatePresence>
  );
}
