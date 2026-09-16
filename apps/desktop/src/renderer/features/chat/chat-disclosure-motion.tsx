import { AnimatePresence, motion, useReducedMotion } from 'motion/react';
import type { ReactNode } from 'react';
import { EASE_OUT } from '@hearth/ui/lib/ease';
import { cn } from '@hearth/ui/lib/utils';

/** Keeps compact disclosure content mounted through a visible enter and exit transition. */
export function ChatDisclosureMotion({ open, className, children }: { open: boolean; className?: string; children: ReactNode }) {
  const reduceMotion = useReducedMotion() ?? false;
  return <AnimatePresence initial={false}>
    {open ? <motion.div
      key="content"
      initial={reduceMotion ? { opacity: 1 } : { height: 0, opacity: 0, y: -4 }}
      animate={{ height: 'auto', opacity: 1, y: 0 }}
      exit={reduceMotion
        ? { height: 0, opacity: 0 }
        : {
            height: 0,
            opacity: 0,
            y: -2,
            transition: {
              height: { duration: 0.16, ease: EASE_OUT },
              opacity: { duration: 0.1, ease: EASE_OUT },
              y: { duration: 0.16, ease: EASE_OUT },
            },
          }}
      transition={reduceMotion
        ? { duration: 0 }
        : {
            height: { duration: 0.22, ease: EASE_OUT },
            opacity: { duration: 0.18, ease: EASE_OUT },
            y: { duration: 0.22, ease: EASE_OUT },
          }}
      className={cn('overflow-hidden', className)}
    >{children}</motion.div> : null}
  </AnimatePresence>;
}
