import type { WindowsMenuCommand } from '../windows-menu';
export interface MenuEditTarget {
  restore(): boolean;
  execute(command: WindowsMenuCommand): boolean;
}
const targets = new WeakMap<HTMLElement, () => MenuEditTarget | null>();
/** Editors retain their own model selections and undo stacks, independent of hidden textareas. */
export function registerMenuEditTarget(
  element: HTMLElement,
  capture: () => MenuEditTarget | null,
): () => void {
  targets.set(element, capture);
  return () => targets.delete(element);
}
export function captureEditorMenuTarget(element: HTMLElement | null): MenuEditTarget | null {
  for (let current = element; current; current = current.parentElement) {
    const capture = targets.get(current);
    if (capture) return capture();
  }
  return null;
}
