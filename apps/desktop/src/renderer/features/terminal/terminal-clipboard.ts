import type { Terminal } from '@xterm/xterm';
import { CLIPBOARD_TEXT_MAX_BYTES, measureClipboardTextBytes } from '../../../clipboard-text';

/** Requests application-owned selection copying without treating Ctrl+C as a copy command. */
export const TERMINAL_APPLICATION_COPY = '\x1b[99;6u';

/** Only supported, running TUIs with mouse-owned selections receive application copy. */
export function canCopyTerminalApplication(
  agentKind: string | undefined,
  writable: boolean,
  mouseTrackingMode: Terminal['modes']['mouseTrackingMode'],
): boolean {
  return (
    (agentKind === 'claude' || agentKind === 'codex') && writable && mouseTrackingMode !== 'none'
  );
}

/** Decodes OSC 52 writes only; clipboard queries never expose local clipboard contents. */
export function decodeTerminalClipboard(value: string): string | undefined {
  const separator = value.indexOf(';');
  if (separator < 0) return undefined;
  const target = value.slice(0, separator);
  const encoded = value.slice(separator + 1);
  if (
    !/^[cpqs0-7]*$/.test(target) ||
    encoded === '?' ||
    encoded.length > Math.ceil(CLIPBOARD_TEXT_MAX_BYTES / 3) * 4 ||
    encoded.length % 4 !== 0 ||
    !/^[A-Za-z0-9+/]*={0,2}$/.test(encoded)
  )
    return undefined;
  try {
    const bytes = Uint8Array.from(atob(encoded), (character) => character.charCodeAt(0));
    if (bytes.length > CLIPBOARD_TEXT_MAX_BYTES) return undefined;
    const text = new TextDecoder('utf-8', { fatal: true }).decode(bytes);
    return measureClipboardTextBytes(text, CLIPBOARD_TEXT_MAX_BYTES).exceededLimit
      ? undefined
      : text;
  } catch {
    return undefined;
  }
}

/** Keeps clipboard side effects on live visible output, never snapshot/history replay. */
export function attachTerminalClipboard(
  terminal: Pick<Terminal, 'parser'>,
  options: {
    isLive(): boolean;
    writeText(text: string): Promise<unknown>;
    onError(reason: unknown): void;
  },
): { dispose(): void } {
  return terminal.parser.registerOscHandler(52, (value) => {
    if (!options.isLive()) return true;
    const text = decodeTerminalClipboard(value);
    if (text !== undefined) void options.writeText(text).catch(options.onError);
    return true;
  });
}

/** The desktop context menu owns right clicks, so TUI mouse reports must not clear its selection. */
export function preserveTerminalSelectionOnRightClick(event: MouseEvent): void {
  if (event.button === 2) event.stopPropagation();
}
