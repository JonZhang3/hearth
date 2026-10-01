type ComposerKeyboardEvent = Pick<
  KeyboardEvent,
  'key' | 'shiftKey' | 'metaKey' | 'ctrlKey' | 'altKey' | 'isComposing'
>;

/** Completion menus must leave modified keys to native text editing and focus navigation. */
export function isComposerMenuKey(event: ComposerKeyboardEvent): boolean {
  return (
    !event.isComposing &&
    !event.shiftKey &&
    !event.metaKey &&
    !event.ctrlKey &&
    !event.altKey &&
    ['ArrowDown', 'ArrowUp', 'Enter', 'Tab', 'Escape'].includes(event.key)
  );
}
