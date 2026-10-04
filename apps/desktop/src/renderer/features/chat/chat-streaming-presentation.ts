import { startTransition, useEffect, useRef, useState } from 'react';
import { useChatForeground } from './chat-foreground';

export const CHAT_STREAMING_PRESENTATION_INTERVAL_MS = 1000 / 30;
export const CHAT_STREAMING_PRESENTATION_DEADLINE_MS = 300;

interface PresentationEntry {
  canonical: string;
  displayed: string;
  boundaries: number[];
  displayedGraphemes: number;
  deadlineAt: number | null;
  batches: Array<{ count: number; at: number }>;
  revealedBase: number;
}

export interface ChatStreamingPresentation {
  content: string;
  settled: boolean;
}

const graphemeSegmenter =
  typeof Intl.Segmenter === 'function'
    ? new Intl.Segmenter(undefined, { granularity: 'grapheme' })
    : null;

/** Splits text without exposing partial surrogate pairs, emoji, or combining sequences. */
export function chatGraphemeBoundaries(content: string): number[] {
  if (!content) return [];
  if (graphemeSegmenter) {
    return [...graphemeSegmenter.segment(content)].map(
      ({ index, segment }) => index + segment.length,
    );
  }
  const boundaries: number[] = [];
  let offset = 0;
  for (const value of Array.from(content)) {
    offset += value.length;
    boundaries.push(offset);
  }
  return boundaries;
}

/** Resegments only the final prior grapheme and appended suffix, where a cluster can still change. */
export function appendChatGraphemeBoundaries(
  previousContent: string,
  previousBoundaries: readonly number[],
  content: string,
): number[] {
  if (!content.startsWith(previousContent) || previousBoundaries.length === 0)
    return chatGraphemeBoundaries(content);
  const mutableStart = previousBoundaries.at(-2) ?? 0;
  return [
    ...previousBoundaries.filter((boundary) => boundary <= mutableStart),
    ...chatGraphemeBoundaries(content.slice(mutableStart)).map(
      (boundary) => mutableStart + boundary,
    ),
  ];
}

/** Chooses the smallest reveal budget that still drains the current backlog by its deadline. */
export function chatStreamingRevealBudget(backlog: number, remainingMs: number): number {
  if (backlog <= 0) return 0;
  const remainingFrames = Math.max(
    1,
    Math.ceil(remainingMs / CHAT_STREAMING_PRESENTATION_INTERVAL_MS),
  );
  return Math.max(1, Math.ceil(backlog / remainingFrames));
}

function initialEntry(content: string): PresentationEntry {
  const boundaries = chatGraphemeBoundaries(content);
  return {
    canonical: content,
    displayed: content,
    boundaries,
    displayedGraphemes: boundaries.length,
    deadlineAt: null,
    batches: [],
    revealedBase: boundaries.length,
  };
}

/** Independent arrival windows avoid releasing a continuous stream in deadline-sized bursts. */
export function chatStreamingBatchProgress(count: number, ageMs: number): number {
  return count * Math.min(1, Math.max(0, ageMs / 180));
}

/** Smooths only live appended content; mounted history and replacement snapshots remain immediate. */
export function useChatStreamingPresentation(
  key: string,
  canonical: string,
  live: boolean,
  immediate = false,
): ChatStreamingPresentation {
  const foregroundActive = useChatForeground();
  // A remounted virtual row starts from the latest snapshot instead of replaying stale buffered text.
  const [initial] = useState(() => initialEntry(canonical));
  const entryRef = useRef<PresentationEntry>(initial);
  const [displayed, setDisplayed] = useState(entryRef.current.displayed);
  const frameRef = useRef<number | null>(null);
  const lastFrameAtRef = useRef(0);
  const reducedMotionRef = useRef(false);
  const wasLiveRef = useRef(live);
  const scheduleRef = useRef<() => void>(() => {});

  useEffect(() => {
    const preference = window.matchMedia('(prefers-reduced-motion: reduce)');
    const update = () => {
      reducedMotionRef.current = preference.matches;
    };
    const syncHidden = () => {
      if (document.visibilityState === 'visible') return;
      const entry = entryRef.current;
      entry.displayed = entry.canonical;
      entry.displayedGraphemes = entry.boundaries.length;
      entry.deadlineAt = null;
      entry.batches = [];
      entry.revealedBase = entry.boundaries.length;
      setDisplayed(entry.canonical);
    };
    update();
    preference.addEventListener('change', update);
    document.addEventListener('visibilitychange', syncHidden);
    return () => {
      preference.removeEventListener('change', update);
      document.removeEventListener('visibilitychange', syncHidden);
    };
  }, [key]);

  useEffect(() => {
    const tick = (now: number) => {
      const entry = entryRef.current;
      const backlog = entry.boundaries.length - entry.displayedGraphemes;
      if (backlog <= 0) {
        entry.deadlineAt = null;
        frameRef.current = null;
        return;
      }
      if (document.visibilityState !== 'visible' || reducedMotionRef.current) {
        entry.displayedGraphemes = entry.boundaries.length;
      } else if (now - lastFrameAtRef.current >= CHAT_STREAMING_PRESENTATION_INTERVAL_MS - 1) {
        while (entry.batches[0] && now - entry.batches[0].at >= 180) {
          entry.revealedBase += entry.batches.shift()!.count;
        }
        const progress =
          entry.revealedBase +
          entry.batches.reduce(
            (total, batch) => total + chatStreamingBatchProgress(batch.count, now - batch.at),
            0,
          );
        entry.displayedGraphemes = Math.min(
          entry.boundaries.length,
          Math.max(entry.displayedGraphemes, Math.floor(progress)),
        );
        lastFrameAtRef.current = now;
      }
      const end = entry.boundaries[entry.displayedGraphemes - 1] ?? 0;
      const next = entry.canonical.slice(0, end);
      if (next !== entry.displayed) {
        entry.displayed = next;
        if (entry.displayedGraphemes === entry.boundaries.length) setDisplayed(next);
        else startTransition(() => setDisplayed(next));
      }
      frameRef.current = requestAnimationFrame(tick);
    };
    scheduleRef.current = () => {
      if (!foregroundActive) return;
      if (frameRef.current === null) frameRef.current = requestAnimationFrame(tick);
    };
    scheduleRef.current();
    return () => {
      if (frameRef.current !== null) cancelAnimationFrame(frameRef.current);
      frameRef.current = null;
    };
  }, [foregroundActive, key]);

  useEffect(() => {
    const entry = entryRef.current;
    const append = canonical.startsWith(entry.canonical);
    const previousCount = entry.boundaries.length;
    const canAnimate = live || wasLiveRef.current || entry.batches.length > 0;
    wasLiveRef.current = live;
    if (canonical !== entry.canonical) {
      entry.boundaries = append
        ? appendChatGraphemeBoundaries(entry.canonical, entry.boundaries, canonical)
        : chatGraphemeBoundaries(canonical);
      entry.canonical = canonical;
    }
    if (
      immediate ||
      !foregroundActive ||
      !canAnimate ||
      !append ||
      document.visibilityState !== 'visible' ||
      reducedMotionRef.current
    ) {
      Object.assign(entry, initialEntry(canonical));
      setDisplayed(canonical);
      return;
    }
    const added = entry.boundaries.length - previousCount;
    if (added > 0) entry.batches.push({ count: added, at: performance.now() });
    if (entry.displayedGraphemes === entry.boundaries.length) {
      entry.displayed = canonical;
      setDisplayed(canonical);
    }
    if (entry.displayed !== canonical) scheduleRef.current();
  }, [canonical, foregroundActive, immediate, key, live]);

  return immediate
    ? { content: canonical, settled: true }
    : { content: displayed, settled: displayed === canonical };
}
