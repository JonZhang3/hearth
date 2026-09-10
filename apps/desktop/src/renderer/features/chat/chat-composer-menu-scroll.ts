/** Keeps the complete active row outside faded edges without scrolling any ancestor. */
export function composerMenuScrollTop({ scrollTop, viewportHeight, scrollHeight, itemTop, itemHeight, fade }: {
  scrollTop: number; viewportHeight: number; scrollHeight: number; itemTop: number; itemHeight: number; fade: number;
}): number {
  const maximum = Math.max(0, scrollHeight - viewportHeight);
  const inset = Math.min(fade, Math.max(0, (viewportHeight - itemHeight) / 2));
  const topInset = scrollTop > 0 ? inset : 0;
  const bottomInset = scrollTop < maximum ? inset : 0;
  const next = itemTop < scrollTop + topInset ? itemTop - inset
    : itemTop + itemHeight > scrollTop + viewportHeight - bottomInset ? itemTop + itemHeight - viewportHeight + inset : scrollTop;
  return Math.max(0, Math.min(maximum, next));
}
