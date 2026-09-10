/** Insets a newly submitted message from the top of the conversation viewport. */
export const CHAT_ANCHOR_OFFSET = 16;

/** Provides only the trailing space required to place the submitted row at the top. */
export function chatEndPadding(viewportHeight: number, anchorStart: number, contentEnd: number): number {
  return Math.max(CHAT_ANCHOR_OFFSET, viewportHeight - CHAT_ANCHOR_OFFSET - (contentEnd - anchorStart));
}

/** Resolves a measured row to the same offset used when restoring its saved position. */
export function chatAnchorScrollTop(start: number): number {
  return Math.max(0, start - CHAT_ANCHOR_OFFSET);
}
