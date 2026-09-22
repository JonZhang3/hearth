'use client';

import { useCallback, useLayoutEffect, useRef, useState } from 'react';

/** Measures the natural content height and the caller's collapsed height in pixels, so a
 * collapse transition can animate real `height` instead of relying on non-animatable clipping
 * such as `-webkit-line-clamp` or a `max-height` class toggle. Keeps both in sync with content
 * and box changes via `ResizeObserver`.
 *
 * `collapse` receives the measured element and its full height and must be a stable reference.
 * It stays with the caller because the collapsed window is a presentation decision: a message
 * bubble clamps to whole lines, while a document preview clamps to a fixed window. */
export function useCollapsibleHeight<T extends HTMLElement>(
  collapse: (element: T, fullHeight: number) => number,
): {
  contentRef: (node: T | null) => void;
  fullHeight: number | null;
  collapsedHeight: number | null;
  isFirstSettle: boolean;
} {
  const [heights, setHeights] = useState<{ full: number; collapsed: number } | null>(null);
  // The element may be mounted conditionally — streamed content appears only once its first
  // token arrives — so the observer is re-established whenever the ref lands on a new node. A
  // callback ref reports that directly, rather than polling `contentRef.current` against state
  // on every render regardless of whether the node actually changed.
  const [element, setElement] = useState<T | null>(null);
  const elementRef = useRef<T | null>(null);
  const contentRef = useCallback((node: T | null) => {
    if (node === elementRef.current) return;
    elementRef.current = node;
    setElement(node);
  }, []);

  useLayoutEffect(() => {
    if (!element) {
      setHeights(null);
      return;
    }
    const measure = () => {
      const full = element.scrollHeight;
      setHeights({ full, collapsed: Math.min(collapse(element, full), full) });
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(element);
    return () => observer.disconnect();
  }, [collapse, element]);

  // The first measurement lands before the browser paints, so it must be applied instantly:
  // freshly rendered content should already look collapsed instead of visibly shrinking down
  // from its full height. Only later changes — open/close toggles and content resizes — animate.
  const hasSettledRef = useRef(false);
  useLayoutEffect(() => {
    if (heights) hasSettledRef.current = true;
  }, [heights]);

  return {
    contentRef,
    fullHeight: heights?.full ?? null,
    collapsedHeight: heights?.collapsed ?? null,
    isFirstSettle: heights !== null && !hasSettledRef.current,
  };
}
