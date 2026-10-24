import { Terminal } from '@xterm/headless';
import { SerializeAddon } from '@xterm/addon-serialize';
import { TerminalKeyboardMode } from '@hearth/core';

const MAX_SNAPSHOT_BYTES = 5 * 1024 * 1024;
const TERMINAL_SCROLLBACK_ROWS = 5_000;
export const SNAPSHOT_TOO_LARGE_MESSAGE = 'Terminal snapshot exceeds 5 MiB.';

/** Keeps authoritative terminal state in Runtime so Renderer mounts are disposable. */
export class HeadlessTerminalModel {
  private readonly terminal: Terminal;
  private readonly serializer = new SerializeAddon();
  readonly keyboardMode = new TerminalKeyboardMode();
  private writes = Promise.resolve();
  private readonly titleListeners = new Set<(title: string) => void>();

  private disposed = false;
  private responses: string[] = [];

  constructor(
    cols: number,
    rows: number,
    private readonly protocol?: {
      respond(data: string): void;
      kittyKeyboard: boolean;
    },
  ) {
    // SerializeAddon reads the proposed buffer API to capture terminal state.
    this.terminal = new Terminal({
      cols,
      rows,
      scrollback: TERMINAL_SCROLLBACK_ROWS,
      allowProposedApi: true,
      vtExtensions: { kittyKeyboard: protocol?.kittyKeyboard ?? false },
    });
    this.terminal.loadAddon(this.serializer);
    // Applications use DA1 as a query barrier. Keep it ordered after view-owned color replies.
    this.terminal.parser.registerCsiHandler({ final: 'c' }, () => true);
    this.terminal.onData((data) => this.responses.push(data));
    this.terminal.parser.registerDcsHandler({ intermediates: '+', final: 'q' }, (query) => {
      this.responses.push(`\x1bP0+r${query}\x1b\\`);
      return true;
    });
    this.terminal.onTitleChange((title) => {
      for (const listener of this.titleListeners) listener(title);
    });
  }

  /** Observes parsed OSC 0/2 titles from the authoritative terminal model. */
  onTitleChange(listener: (title: string) => void): () => void {
    this.titleListeners.add(listener);
    return () => this.titleListeners.delete(listener);
  }

  /** Applies one output chunk and resolves after xterm has parsed it. */
  write(data: string, options: { respond?: boolean } = {}): Promise<void> {
    this.writes = this.writes.then(async () => {
      if (this.disposed) return;
      this.keyboardMode.scan(data);
      this.responses = [];
      await new Promise<void>((resolve) => this.terminal.write(data, resolve));
      const responses = this.responses;
      this.responses = [];
      // Only live output may query the PTY; replay must never manufacture input.
      if (options.respond && !this.disposed) {
        for (const response of responses) this.protocol?.respond(response);
      }
    });
    return this.writes;
  }

  /** Clears authoritative scrollback after all preceding output has been applied. */
  async clear(): Promise<void> {
    this.writes = this.writes.then(() => {
      this.terminal.clear();
      this.terminal.scrollToBottom();
    });
    await this.writes;
  }

  resize(cols: number, rows: number): void {
    this.terminal.resize(cols, rows);
  }

  /** Reports the authoritative active buffer after all writes observed by the caller have settled. */
  get screen(): 'normal' | 'alternate' {
    return this.terminal.buffer.active.type;
  }

  async serialize(scrollbackRows?: number): Promise<string> {
    await this.writes;
    let rows = scrollbackRows;
    // SerializeAddon preserves tracking but omits encoding. Without SGR, restored mouse
    // events become legacy binary reports instead of the application's negotiated input.
    const encoding = (
      this.terminal as unknown as {
        _core: { mouseStateService: { activeEncoding: string } };
      }
    )._core.mouseStateService.activeEncoding;
    const mouseMode =
      encoding === 'SGR' ? '\x1b[?1006h' : encoding === 'SGR_PIXELS' ? '\x1b[?1016h' : '';
    const serialize = () =>
      this.serializer.serialize(rows === undefined ? undefined : { scrollback: rows }) + mouseMode;
    let ansi = serialize();
    while (
      Buffer.byteLength(ansi, 'utf8') > MAX_SNAPSHOT_BYTES &&
      (rows ?? TERMINAL_SCROLLBACK_ROWS) > 0
    ) {
      rows = Math.floor((rows ?? TERMINAL_SCROLLBACK_ROWS) / 2);
      ansi = serialize();
    }
    if (Buffer.byteLength(ansi, 'utf8') > MAX_SNAPSHOT_BYTES)
      throw new Error(SNAPSHOT_TOO_LARGE_MESSAGE);
    return ansi;
  }

  dispose(): void {
    this.disposed = true;
    this.serializer.dispose();
    this.terminal.dispose();
  }
}
