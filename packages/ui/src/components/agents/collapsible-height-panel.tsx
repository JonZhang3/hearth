'use client';

import { motion, type HTMLMotionProps } from 'motion/react';
import type { ReactNode } from 'react';
import { cn } from '@hearth/ui/lib/utils';

export interface CollapsibleHeightPanelProps extends Omit<
  HTMLMotionProps<'div'>,
  'animate' | 'children' | 'initial' | 'style'
> {
  /** From `useCollapsibleHeight<HTMLDivElement>`; attached to the measured content, not this frame. */
  contentRef: (node: HTMLDivElement | null) => void;
  /** The frame's animated height — `'auto'` once expanded, a measured pixel value once collapsed. */
  height: number | 'auto';
  /** The collapsed window stated in CSS, applied only while `height` is still `'auto'`. A
   * measurement lands a commit after the mount, so without it that first commit lays the content
   * out at full height — and a virtualized list measures rows as they mount, recording that
   * height and positioning everything below the row against it. A conservative upper bound is
   * enough; the measured value takes over on the next commit. */
  collapsedWindow?: string;
  contentClassName?: string;
  children?: ReactNode;
}

/** Clips a measured element to an animated `height`, for a collapse driven by
 * `useCollapsibleHeight`. Owns only the DOM/Motion wiring the two collapse
 * styles in this codebase share — a message bubble clamping to whole lines
 * and a document preview clamping to a fixed window; the mask-image fade
 * distance and transition curve are presentation decisions the two differ
 * on, so callers still supply those through `className`/`transition`. */
export function CollapsibleHeightPanel({
  contentRef,
  height,
  collapsedWindow,
  contentClassName,
  className,
  children,
  ...props
}: CollapsibleHeightPanelProps) {
  return (
    <motion.div
      initial={false}
      // Motion must own `height` from the very first render. Handing it `false` while the
      // height is still unmeasured leaves the element permanently unmanaged, so the collapsed
      // height never lands and the content stays at full height until something re-triggers it.
      animate={{ height }}
      className={cn('transition-[mask-image] duration-200', className)}
      style={{ overflow: 'hidden', maxHeight: height === 'auto' ? collapsedWindow : undefined }}
      {...props}
    >
      <div ref={contentRef} className={contentClassName}>
        {children}
      </div>
    </motion.div>
  );
}
