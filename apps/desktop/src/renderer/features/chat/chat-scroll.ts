/** Insets a newly submitted message from the top of the conversation viewport. */
export const CHAT_ANCHOR_OFFSET = 24;

/** Avoids deferred row removal when its destination viewport would contain unmounted rows. */
export function canAnimateChatRowCollapse(
  rows: readonly { id: string }[],
  measurements: readonly { start: number; end: number }[],
  removedIds: ReadonlySet<string>,
  mountedIds: ReadonlySet<string>,
  viewport: { scrollTop: number; height: number; totalHeight: number },
): boolean {
  let removedHeight = 0;
  const survivors: Array<{ id: string; start: number; end: number }> = [];
  for (let index = 0; index < rows.length; index++) {
    const row = rows[index]!;
    const item = measurements[index];
    if (!item) return false;
    if (removedIds.has(row.id)) removedHeight += item.end - item.start;
    else
      survivors.push({
        id: row.id,
        start: item.start - removedHeight,
        end: item.end - removedHeight,
      });
  }
  const scrollTop = Math.min(
    viewport.scrollTop,
    Math.max(0, viewport.totalHeight - removedHeight - viewport.height),
  );
  return survivors.every(
    (row) =>
      row.end <= scrollTop || row.start >= scrollTop + viewport.height || mountedIds.has(row.id),
  );
}

/** Frame-rate independent, monotonic following without overshoot or restarting on new output. */
export function chatFollowStep(current: number, target: number, elapsedMs: number): number {
  if (target <= current || target - current <= 0.5) return target;
  if (elapsedMs <= 0) return current;
  // Chromium may quantize scrollTop to whole CSS pixels. Subpixel-only progress
  // can otherwise stall forever near the end, especially on high-refresh displays.
  const next = Math.min(
    target,
    current + Math.max(1, (target - current) * -Math.expm1(-elapsedMs / 70)),
  );
  return target - next <= 0.5 ? target : next;
}

/** Treats a small trailing gap as the bottom so fractional layout changes do not disable following. */
export const CHAT_FOLLOW_OUTPUT_THRESHOLD = 96;

/** Uses the same exact-end boundary as resuming manual bottom following. */
export function chatShouldShowScrollToBottom(
  following: boolean,
  scrollHeight: number,
  scrollTop: number,
  clientHeight: number,
): boolean {
  return !following && scrollHeight - scrollTop - clientHeight > 0.5;
}

/** Lets nested scrollers consume navigation before the Timeline changes follow mode.
 * An exhausted child with normal overscroll behavior still chains to the Timeline. */
export function chatChildConsumesScroll(
  target: EventTarget | null,
  viewport: HTMLElement,
  deltaY?: number,
): boolean {
  // Adopted nodes and nodes created after a move can belong to different JS realms.
  let element =
    target && 'nodeType' in target && target.nodeType === 1 ? (target as Element) : null;
  while (element && element !== viewport) {
    const style = element.ownerDocument.defaultView!.getComputedStyle(element);
    if (/^(auto|scroll)$/.test(style.overflowY) && element.scrollHeight > element.clientHeight) {
      if (
        deltaY === undefined ||
        (deltaY < 0 && element.scrollTop > 0) ||
        (deltaY > 0 && element.scrollTop + element.clientHeight < element.scrollHeight) ||
        /^(contain|none)$/.test(style.overscrollBehaviorY)
      )
        return true;
    }
    element = element.parentElement;
  }
  return false;
}

/** Reports whether the viewport is close enough to the end to keep following output. */
export function chatShouldFollowOutput(
  scrollHeight: number,
  scrollTop: number,
  clientHeight: number,
): boolean {
  return scrollHeight - scrollTop - clientHeight < CHAT_FOLLOW_OUTPUT_THRESHOLD;
}

/** Gives an in-flight history restoration priority over automatic bottom following. */
export function chatShouldPinToBottom(followOutput: boolean, restoringHistory: boolean): boolean {
  return followOutput && !restoringHistory;
}

/** Starts a following Timeline at its estimated end before the first visible virtualizer frame.
 * The browser clamps this finite offset to the live scroll range while the virtualizer uses it to
 * render the final rows immediately. */
export function chatInitialScrollOffset(followOutput: boolean): number {
  return followOutput ? Number.MAX_SAFE_INTEGER : 0;
}

/** Stops following on any upward movement and resumes only after the viewport reaches the exact end. */
export function chatFollowOutputAfterScroll(
  wasFollowing: boolean,
  previousScrollTop: number,
  scrollHeight: number,
  scrollTop: number,
  clientHeight: number,
): boolean {
  const distanceToEnd = scrollHeight - scrollTop - clientHeight;
  const atEnd = distanceToEnd <= 0.5;
  const movedUp = scrollTop < previousScrollTop && !atEnd;
  return !movedUp && (wasFollowing ? distanceToEnd < CHAT_FOLLOW_OUTPUT_THRESHOLD : atEnd);
}

/** Provides temporary trailing space within the viewport area not covered by the Composer. */
export function chatEndPadding(
  availableHeight: number,
  anchorStart: number,
  contentEnd: number,
  anchorActive = true,
): number {
  if (!anchorActive) return CHAT_ANCHOR_OFFSET;
  return Math.max(
    CHAT_ANCHOR_OFFSET,
    availableHeight - CHAT_ANCHOR_OFFSET - (contentEnd - anchorStart),
  );
}

/** Resolves a measured row to the same offset used when restoring its saved position. */
export function chatAnchorScrollTop(start: number): number {
  return Math.max(0, start - CHAT_ANCHOR_OFFSET);
}

/** Describes how a disclosure collapse should reconcile the viewport with the shrinking row. */
export type ChatDisclosureAnchorPlan =
  { kind: 'none' } | { kind: 'glide'; offset: number } | { kind: 'jump'; offset: number };

/** Resolves the reading position a collapse must land on, given the row's live geometry.
 *
 * A collapsing row keeps its own `start`; only the rows below it move. Writing the saved
 * offset directly would therefore travel the whole distance in the first frame, reading as a
 * jump back to the heading followed by the collapse. Splitting on the distance keeps a short
 * correction synchronised with the height animation and turns a long one into a deliberate
 * landing instead of an uninformative blur. */
export function chatDisclosureAnchorPlan({
  rowStart,
  rowEnd,
  scrollTop,
  clientHeight,
  savedOffset,
}: {
  rowStart: number;
  rowEnd: number;
  scrollTop: number;
  clientHeight: number;
  savedOffset?: number;
}): ChatDisclosureAnchorPlan {
  // Entirely above the fold the virtualizer compensates the size change itself, and entirely
  // below the fold nothing visible moves; both leave the reading position already correct.
  if (rowEnd <= scrollTop) return { kind: 'none' };
  if (rowStart >= scrollTop + clientHeight) return { kind: 'none' };
  const offset = savedOffset ?? scrollTop - rowStart;
  return Math.abs(rowStart + offset - scrollTop) <= clientHeight
    ? { kind: 'glide', offset }
    : { kind: 'jump', offset };
}

/** Keeps a resolved anchor inside the scroll range the collapsed content leaves behind. */
export function chatClampScrollTop(
  scrollTop: number,
  scrollHeight: number,
  clientHeight: number,
): number {
  return Math.max(0, Math.min(scrollTop, scrollHeight - clientHeight));
}

/** Maps a captured minimap pointer to the Timeline scroll range. */
export function chatMinimapScrollTop(
  pointerOffset: number,
  trackHeight: number,
  thumbHeight: number,
  grabOffset: number,
  scrollHeight: number,
  clientHeight: number,
): number {
  const trackRange = Math.max(0, trackHeight - thumbHeight);
  const scrollRange = Math.max(0, scrollHeight - clientHeight);
  if (trackRange === 0 || scrollRange === 0) return 0;
  const thumbTop = Math.max(0, Math.min(trackRange, pointerOffset - grabOffset));
  return (thumbTop / trackRange) * scrollRange;
}

/** Resolves standard scrollbar keys without coupling keyboard handling to React. */
export function chatMinimapKeyboardScrollTop(
  key: string,
  scrollTop: number,
  scrollHeight: number,
  clientHeight: number,
): number | undefined {
  const maximum = Math.max(0, scrollHeight - clientHeight);
  const page = clientHeight * 0.9;
  const target =
    key === 'ArrowUp'
      ? scrollTop - 40
      : key === 'ArrowDown'
        ? scrollTop + 40
        : key === 'PageUp'
          ? scrollTop - page
          : key === 'PageDown'
            ? scrollTop + page
            : key === 'Home'
              ? 0
              : key === 'End'
                ? maximum
                : undefined;
  return target === undefined ? undefined : Math.max(0, Math.min(maximum, target));
}

/** A bounded send transition, independent of frame rate and exact at its deadline. */
export function chatSendScrollStep(start: number, target: number, elapsedMs: number): number {
  const progress = Math.min(1, Math.max(0, elapsedMs / 300));
  return start + (target - start) * (1 - (1 - progress) ** 3);
}
