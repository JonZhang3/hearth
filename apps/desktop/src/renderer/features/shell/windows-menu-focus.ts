import { captureEditorMenuTarget } from '../../menu-edit-target';
/** Preserve the original editing surface while the menu temporarily owns DOM focus. */
export function captureMenuFocus(document: Document) {
  const element = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  const editor = captureEditorMenuTarget(element);
  const field =
    element instanceof HTMLInputElement || element instanceof HTMLTextAreaElement ? element : null;
  const start = field?.selectionStart ?? null;
  const end = field?.selectionEnd ?? null;
  const direction = field?.selectionDirection ?? undefined;
  const selection = document.getSelection();
  const ranges = selection
    ? Array.from({ length: selection.rangeCount }, (_, i) => selection.getRangeAt(i).cloneRange())
    : [];
  let guestId: number | undefined;
  if (element?.tagName === 'WEBVIEW') {
    try {
      guestId = (element as Electron.WebviewTag).getWebContentsId();
    } catch {
      guestId = -1;
    } // Let the bridge reject an unready guest; never fall back to the host.
  }
  return {
    guestId,
    execute: editor?.execute,
    restore(): boolean {
      if (editor) return editor.restore();
      if (!element?.isConnected) return false;
      element.focus({ preventScroll: true });
      if (field && start !== null && end !== null) field.setSelectionRange(start, end, direction);
      else if (
        selection &&
        ranges.length &&
        ranges.every((range) => range.commonAncestorContainer.isConnected)
      ) {
        selection.removeAllRanges();
        ranges.forEach((range) => selection.addRange(range));
      }
      return true;
    },
  };
}
