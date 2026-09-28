import { basename } from 'node:path';

const BRACKETED_PASTE_START = '\x1b[200~';
const BRACKETED_PASTE_END = '\x1b[201~';

/** Builds the exact interactive-shell input used to submit one saved command. */
export function buildScriptCommandSubmission(command: string, shellName: string): string {
  const name = basename(shellName).toLowerCase();
  const pasteSafe = ['bash', 'zsh', 'fish'].includes(name);
  const trailingTerminator = /\r\n$|\r$|\n$/u.exec(command)?.[0] ?? '';
  const body = trailingTerminator ? command.slice(0, -trailingTerminator.length) : command;
  if (pasteSafe && (body.includes('\n') || body.includes('\r'))) {
    return `${BRACKETED_PASTE_START}${body}${BRACKETED_PASTE_END}\r`;
  }
  return trailingTerminator ? command : `${command}\r`;
}

/** Markerless completion requires a foreground command before a later Shell observation. */
export function observeMarkerlessScriptForeground(
  foregroundObserved: boolean,
  kind: 'agent' | 'shell' | 'other' | 'unknown',
): { foregroundObserved: boolean; finished: boolean } {
  if (kind === 'shell') {
    return { foregroundObserved, finished: foregroundObserved };
  }
  if (kind === 'agent' || kind === 'other') {
    return { foregroundObserved: true, finished: false };
  }
  return { foregroundObserved, finished: false };
}
