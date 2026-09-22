import type { TerminalExit } from '@hearth/contracts';

/** Formats the durable exit state shown after both live exits and snapshot hydration. */
export function terminalExitMarker(exit: Pick<TerminalExit, 'reason'>): string {
  return `\r\n\x1b[2m── session ${exit.reason} ──\x1b[0m\r\n`;
}
