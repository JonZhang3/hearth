import type { editor } from 'monaco-editor';

import { createScrollbarActivity } from '../../theme/scrollbar-activity';

/** Shares one activity deadline across all editors in a host, including both sides of a Diff. */
export function installMonacoScrollbarActivity(
  instances: readonly editor.ICodeEditor[],
  host: HTMLElement,
): () => void {
  const activity = createScrollbarActivity();
  // The modified editor is last in a Diff; its cached geometry also drives the overview ruler.
  const overviewEditor = instances.at(-1);
  const syncOverviewOverflow = (): void => {
    if (!overviewEditor) return;
    const overflow = String(
      overviewEditor.getScrollHeight() > overviewEditor.getLayoutInfo().height,
    );
    if (host.dataset.scrollbarOverflow !== overflow) host.dataset.scrollbarOverflow = overflow;
  };
  const markActive = (): void => {
    activity.mark(host);
  };
  const finishDrag = (): void => {
    delete host.dataset.scrollbarDragging;
  };
  const onPointerDown = (event: PointerEvent): void => {
    if (!(event.target instanceof Element) || !event.target.closest('.scrollbar, .diffOverview'))
      return;
    host.dataset.scrollbarDragging = 'true';
    markActive();
  };
  const scrollListeners = instances.map((instance) =>
    instance.onDidScrollChange((event) => {
      if (instance === overviewEditor && event.scrollHeightChanged) syncOverviewOverflow();
      if (event.scrollTopChanged || event.scrollLeftChanged) markActive();
    }),
  );
  const layoutListener = overviewEditor?.onDidLayoutChange(syncOverviewOverflow);
  syncOverviewOverflow();
  host.addEventListener('pointerdown', onPointerDown, true);
  window.addEventListener('pointerup', finishDrag, true);
  window.addEventListener('pointercancel', finishDrag, true);
  return () => {
    for (const listener of scrollListeners) listener.dispose();
    layoutListener?.dispose();
    host.removeEventListener('pointerdown', onPointerDown, true);
    window.removeEventListener('pointerup', finishDrag, true);
    window.removeEventListener('pointercancel', finishDrag, true);
    activity.dispose();
    delete host.dataset.scrollbarDragging;
    delete host.dataset.scrollbarOverflow;
  };
}
