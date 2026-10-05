'use client';

import { motion, type HTMLMotionProps, useReducedMotion } from 'motion/react';
import { useLayoutEffect, useRef, useState, type CSSProperties, type ReactNode } from 'react';
import { EASE_OUT } from '@hearth/ui/lib/ease';
import { cn } from '@hearth/ui/lib/utils';

// Height uses Motion's JS clock. An update subscriber keeps opacity on that clock too,
// instead of handing it to WAAPI and sampling a different frame when motion reverses.
const synchronizeLayoutFrame = () => {};

export interface AgentDisclosureProps extends Omit<
  HTMLMotionProps<'div'>,
  'animate' | 'initial' | 'children'
> {
  open: boolean;
  openHeight?: CSSProperties['height'];
  children?: ReactNode;
}

/** Keeps layout height, opacity, and movement synchronized while retaining content for reversals. */
export function AgentDisclosure({
  open,
  openHeight = 'auto',
  className,
  style,
  transition,
  children,
  onUpdate,
  ...props
}: AgentDisclosureProps) {
  const reduce = useReducedMotion() ?? false;
  const contentRef = useRef<HTMLDivElement>(null);
  const [contentHeight, setContentHeight] = useState<number>();
  useLayoutEffect(() => {
    const content = contentRef.current;
    if (!content || openHeight !== 'auto') return;
    // Numeric targets avoid remeasuring `auto` by temporarily resetting styles during reversals.
    const measure = () => setContentHeight(content.getBoundingClientRect().height);
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(content);
    return () => observer.disconnect();
  }, [openHeight]);
  const expandedHeight = openHeight === 'auto' ? (contentHeight ?? 'auto') : openHeight;

  return (
    <motion.div
      {...props}
      aria-hidden={!open}
      inert={!open}
      initial={false}
      onUpdate={onUpdate ?? synchronizeLayoutFrame}
      animate={
        reduce
          ? { height: open ? expandedHeight : 0, opacity: open ? 1 : 0 }
          : {
              height: open ? expandedHeight : 0,
              opacity: open ? 1 : 0,
              y: open ? 0 : -4,
            }
      }
      transition={
        transition ?? {
          duration: reduce ? 0 : open ? 0.22 : 0.14,
          ease: EASE_OUT,
        }
      }
      className={cn('overflow-hidden', className)}
      style={{
        ...style,
        pointerEvents: open ? undefined : 'none',
        transformOrigin: 'top',
      }}
    >
      <div ref={contentRef} className="flow-root">
        {children}
      </div>
    </motion.div>
  );
}
