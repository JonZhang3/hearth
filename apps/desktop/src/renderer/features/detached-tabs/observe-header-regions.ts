import type { DetachedHeaderRegions } from '@hearth/contracts';

/** Measure the existing Header in its own window, whose resize/render cycle owns these nodes. */
export function observeHeaderRegions(
  header: HTMLElement,
  publish: (regions: DetachedHeaderRegions) => void,
): () => void {
  const host = header.ownerDocument.defaultView as (Window & typeof globalThis) | null;
  if (!host) return () => {};
  const controls = [...header.querySelectorAll('button, [data-native-window-controls]')];
  const rect = (element: Element) => {
    const { x, y, width, height } = element.getBoundingClientRect();
    return { x, y, width, height };
  };
  const update = () => publish({ bounds: rect(header), excluded: controls.map(rect) });
  // A Portal keeps the opener's JavaScript realm. Its global ResizeObserver can stop
  // delivering while that opener is hidden, even though this host remains visible.
  const observer = new host.ResizeObserver(update);
  observer.observe(header);
  for (const control of controls) observer.observe(control);
  host.addEventListener('resize', update);
  update();
  return () => {
    host.removeEventListener('resize', update);
    observer.disconnect();
  };
}
