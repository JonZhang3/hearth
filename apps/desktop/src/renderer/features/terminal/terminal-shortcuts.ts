import { matchesKeyboardShortcut } from '../shortcuts/shortcut-registry';

export type TerminalShortcutAction = 'copy' | 'select-all' | 'paste';

interface TerminalShortcutEvent {
  altKey: boolean;
  ctrlKey: boolean;
  key: string;
  metaKey: boolean;
  shiftKey: boolean;
}

/** Resolves Terminal-owned shortcuts without consuming bare shell control-key input. */
export function resolveTerminalShortcutAction(
  event: TerminalShortcutEvent,
  platform: string,
): TerminalShortcutAction | undefined {
  if (matchesKeyboardShortcut('terminal.copy', event, platform)) return 'copy';
  if (matchesKeyboardShortcut('terminal.selectAll', event, platform)) return 'select-all';
  if (matchesKeyboardShortcut('terminal.paste', event, platform)) return 'paste';
  return undefined;
}
