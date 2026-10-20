export interface ChatComposerLayout {
  compactControls: boolean;
}

/** Resolves Composer controls from its own width instead of the application viewport. */
export function chatComposerLayout(width: number | null): ChatComposerLayout {
  return {
    compactControls: width !== null && width < 620,
  };
}

/** Observe the Portal's current window, including while its opener is backgrounded. */
export function observeComposerSize(
  composer: HTMLElement,
  publish: (width: number, height: number) => void,
): () => void {
  const host = composer.ownerDocument.defaultView as (Window & typeof globalThis) | null;
  if (!host) return () => {};
  const measure = () => publish(composer.clientWidth, composer.clientHeight);
  const observer = new host.ResizeObserver(measure);
  observer.observe(composer);
  host.addEventListener('resize', measure);
  measure();
  return () => {
    observer.disconnect();
    host.removeEventListener('resize', measure);
  };
}
