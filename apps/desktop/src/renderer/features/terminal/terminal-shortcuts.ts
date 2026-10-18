import { TERMINAL_APPLICATION_COPY } from './terminal-clipboard';
import { matchesKeyboardShortcut } from '../shortcuts/shortcut-registry';

export type TerminalShortcutAction =
  | { kind: 'copy' }
  | { kind: 'select-all' }
  | { kind: 'find' }
  | { kind: 'input'; data: string }
  | { kind: 'scroll'; position: 'top' | 'bottom' };

interface TerminalShortcutEvent {
  altKey: boolean;
  ctrlKey: boolean;
  key: string;
  metaKey: boolean;
  shiftKey: boolean;
  type?: string;
  repeat?: boolean;
}

/** Keeps paste on the browser clipboard path before enhanced keyboard encoding runs. */
export function isTerminalPasteShortcut(event: TerminalShortcutEvent, platform: string): boolean {
  if (event.key.toLowerCase() !== 'v' || event.altKey || event.metaKey !== (platform === 'darwin'))
    return false;
  return platform === 'darwin'
    ? !event.ctrlKey && !event.shiftKey
    : event.ctrlKey && event.shiftKey;
}

/** Resolves Terminal-owned shortcuts without consuming bare shell control-key input. */
export function resolveTerminalShortcutAction(
  event: TerminalShortcutEvent,
  platform: string,
  keyboardFlags = 0,
  copyContext = { hasSelection: true, applicationCopy: false },
): TerminalShortcutAction | undefined {
  if (matchesKeyboardShortcut('terminal.copy', event, platform)) {
    if (copyContext.hasSelection) return { kind: 'copy' };
    if (copyContext.applicationCopy) return { kind: 'input', data: TERMINAL_APPLICATION_COPY };
    return undefined;
  }
  if (matchesKeyboardShortcut('terminal.selectAll', event, platform)) return { kind: 'select-all' };
  if (matchesKeyboardShortcut('terminal.find', event, platform)) return { kind: 'find' };
  if (event.key === 'Enter' && !event.altKey && !event.metaKey) {
    const modifier =
      event.shiftKey && !event.ctrlKey ? 2 : event.ctrlKey && !event.shiftKey ? 5 : 0;
    if (modifier) {
      const type = event.type ?? 'keydown';
      if (type === 'keypress' || (type === 'keyup' && !(keyboardFlags & 2))) return undefined;
      if (keyboardFlags > 0) {
        const eventType =
          keyboardFlags & 2 ? (type === 'keyup' ? ':3' : event.repeat ? ':2' : '') : '';
        return { kind: 'input', data: `\x1b[13;${modifier}${eventType}u` };
      }
      if (type === 'keydown' && modifier === 2) return { kind: 'input', data: '\x1b\r' };
    }
  }
  if (keyboardFlags > 0) return undefined;
  if (
    event.ctrlKey &&
    !event.shiftKey &&
    !event.altKey &&
    !event.metaKey &&
    event.key === 'Backspace'
  )
    return { kind: 'input', data: '\x17' };
  if (
    platform === 'darwin' &&
    event.metaKey &&
    !event.ctrlKey &&
    !event.altKey &&
    !event.shiftKey
  ) {
    const data: Record<string, string> = {
      Backspace: '\x15',
      Delete: '\x0b',
      ArrowLeft: '\x01',
      ArrowRight: '\x05',
    };
    if (event.key in data) return { kind: 'input', data: data[event.key]! };
    if (event.key === 'ArrowUp' || event.key === 'ArrowDown')
      return { kind: 'scroll', position: event.key === 'ArrowUp' ? 'top' : 'bottom' };
  }
  if (!event.metaKey && !event.ctrlKey && event.altKey && !event.shiftKey) {
    if (event.key === 'Backspace') return { kind: 'input', data: '\x1b\x7f' };
    if (event.key === 'ArrowLeft') return { kind: 'input', data: '\x1bb' };
    if (event.key === 'ArrowRight') return { kind: 'input', data: '\x1bf' };
  }
  if (platform === 'linux' && !event.metaKey && event.ctrlKey && !event.altKey && !event.shiftKey) {
    if (event.key === 'ArrowLeft') return { kind: 'input', data: '\x1bb' };
    if (event.key === 'ArrowRight') return { kind: 'input', data: '\x1bf' };
  }
  return undefined;
}
