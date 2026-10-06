'use client';

import { AnimatePresence, motion, useReducedMotion } from 'motion/react';
import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react';
import { EASE_OUT } from '@hearth/ui/lib/ease';
import { cn } from '@hearth/ui/lib/utils';

const BURST_DURATION_MS = 320;
const BURST_DURATION_SECONDS = BURST_DURATION_MS / 1000;

const PARTICLES = [
  { angle: 0, distance: 26, size: 4, delay: 0 },
  { angle: 36, distance: 21, size: 3, delay: 0.02 },
  { angle: 72, distance: 27, size: 3.5, delay: 0.01 },
  { angle: 108, distance: 22, size: 2.5, delay: 0.04 },
  { angle: 144, distance: 25, size: 4, delay: 0.01 },
  { angle: 180, distance: 23, size: 3, delay: 0.03 },
  { angle: 216, distance: 28, size: 3.5, delay: 0 },
  { angle: 252, distance: 21, size: 2.5, delay: 0.04 },
  { angle: 288, distance: 26, size: 4, delay: 0.02 },
  { angle: 324, distance: 23, size: 3, delay: 0.03 },
] as const;

export interface BubbleBurstRenderState {
  /** Starts the burst once. Further calls are ignored until the action settles. */
  burst: () => void;
  bursting: boolean;
}

export interface BubbleBurstProps {
  children: (state: BubbleBurstRenderState) => ReactNode;
  /** Runs after the decorative burst finishes, or immediately when reduced motion is enabled. */
  onBurst: () => void | Promise<void>;
  /** Fades and scales the control in on mount, unless reduced motion is enabled. */
  animateEnter?: boolean;
  disabled?: boolean;
  className?: string;
}

const wait = (duration: number) =>
  new Promise<void>((resolve) => {
    window.setTimeout(resolve, duration);
  });

/** Adds a replayable bubble-pop effect around an arbitrary interactive control. */
export function BubbleBurst({
  children,
  onBurst,
  animateEnter = false,
  disabled = false,
  className,
}: BubbleBurstProps) {
  const reduce = useReducedMotion();
  const [bursting, setBursting] = useState(false);
  const burstingRef = useRef(false);
  const mounted = useRef(true);

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);

  const burst = useCallback(() => {
    if (disabled || burstingRef.current) return;
    burstingRef.current = true;
    setBursting(true);

    const run = async () => {
      if (!reduce) await wait(BURST_DURATION_MS);
      try {
        await onBurst();
      } finally {
        burstingRef.current = false;
        if (mounted.current) setBursting(false);
      }
    };

    void run();
  }, [disabled, onBurst, reduce]);

  return (
    <motion.span
      className={cn('relative inline-flex shrink-0', className)}
      data-bursting={bursting}
      initial={animateEnter && !reduce ? { opacity: 0, scale: 0.8 } : false}
      animate={{ opacity: 1, scale: 1 }}
      transition={{ duration: reduce ? 0 : 0.2, ease: EASE_OUT }}
    >
      <motion.span
        className="inline-flex"
        animate={
          bursting && !reduce
            ? { opacity: [1, 0.9, 0], scale: [1, 0.88, 0.62] }
            : { opacity: 1, scale: 1 }
        }
        transition={{ duration: reduce ? 0 : 0.18, ease: EASE_OUT }}
      >
        {children({ burst, bursting })}
      </motion.span>

      <AnimatePresence>
        {bursting && !reduce ? (
          <motion.span
            key="burst"
            className="pointer-events-none absolute inset-0"
            aria-hidden="true"
            initial={{ opacity: 1 }}
            animate={{ opacity: 1 }}
            exit={{ opacity: 0 }}
          >
            <motion.span
              className="absolute inset-0 rounded-full border-[1.5px] border-current"
              initial={{ opacity: 0.8, scale: 0.45 }}
              animate={{ opacity: [0.8, 0.45, 0], scale: [0.45, 1.3, 1.75] }}
              transition={{ duration: 0.28, ease: EASE_OUT }}
            />
            <motion.span
              className="absolute -inset-1 rounded-full border border-current"
              initial={{ opacity: 0.55, scale: 0.35 }}
              animate={{ opacity: [0.55, 0.28, 0], scale: [0.35, 1.15, 1.55] }}
              transition={{ duration: 0.3, delay: 0.02, ease: EASE_OUT }}
            />
            {PARTICLES.map(({ angle, distance, size, delay }) => {
              const radians = (angle * Math.PI) / 180;
              return (
                <motion.span
                  key={angle}
                  className="absolute top-1/2 left-1/2 rounded-full bg-current"
                  style={{ width: size, height: size, marginTop: -size / 2, marginLeft: -size / 2 }}
                  initial={{ opacity: 0, scale: 0.35, x: 0, y: 0 }}
                  animate={{
                    opacity: [0, 0.95, 0.8, 0],
                    scale: [0.35, 1.15, 0.9, 0.15],
                    x: Math.cos(radians) * distance,
                    y: Math.sin(radians) * distance,
                  }}
                  transition={{
                    duration: BURST_DURATION_SECONDS - delay,
                    delay,
                    ease: EASE_OUT,
                    times: [0, 0.18, 0.65, 1],
                  }}
                />
              );
            })}
          </motion.span>
        ) : null}
      </AnimatePresence>
    </motion.span>
  );
}
