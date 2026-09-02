import type { editor } from 'monaco-editor';

import { SCROLLBAR_IDLE_DELAY_MS } from '../../theme/scrollbar-state';

/** Binds Monaco model scrolling and thumb dragging to the shared visibility attributes. */
export function installMonacoScrollbarActivity(
  instance: editor.ICodeEditor,
  host: HTMLElement,
): () => void {
  const container = instance.getContainerDomNode();
  let idleTimer: number | undefined;
  const markActive = (): void => {
    host.dataset.scrollbarActive = 'true';
    if (idleTimer !== undefined) window.clearTimeout(idleTimer);
    idleTimer = window.setTimeout(() => {
      delete host.dataset.scrollbarActive;
      idleTimer = undefined;
    }, SCROLLBAR_IDLE_DELAY_MS);
  };
  const finishDrag = (): void => { delete host.dataset.scrollbarDragging; };
  const onPointerDown = (event: PointerEvent): void => {
    if (!(event.target instanceof Element) || !event.target.closest('.scrollbar')) return;
    host.dataset.scrollbarDragging = 'true';
    markActive();
  };
  const scrollListener = instance.onDidScrollChange((event) => {
    if (event.scrollTopChanged || event.scrollLeftChanged) markActive();
  });
  container.addEventListener('pointerdown', onPointerDown, true);
  window.addEventListener('pointerup', finishDrag, true);
  window.addEventListener('pointercancel', finishDrag, true);
  return () => {
    scrollListener.dispose();
    container.removeEventListener('pointerdown', onPointerDown, true);
    window.removeEventListener('pointerup', finishDrag, true);
    window.removeEventListener('pointercancel', finishDrag, true);
    if (idleTimer !== undefined) window.clearTimeout(idleTimer);
    delete host.dataset.scrollbarActive;
    delete host.dataset.scrollbarDragging;
  };
}
