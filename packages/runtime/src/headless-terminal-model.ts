import { Terminal } from '@xterm/headless';
import { SerializeAddon } from '@xterm/addon-serialize';

const MAX_SNAPSHOT_BYTES = 5 * 1024 * 1024;
const TERMINAL_SCROLLBACK_ROWS = 5_000;
export const SNAPSHOT_TOO_LARGE_MESSAGE = 'Terminal snapshot exceeds 5 MiB.';

/** Keeps authoritative terminal state in Runtime so Renderer mounts are disposable. */
export class HeadlessTerminalModel {
  private readonly terminal: Terminal;
  private readonly serializer = new SerializeAddon();
  private writes = Promise.resolve();

  constructor(cols: number, rows: number) {
    // SerializeAddon reads the proposed buffer API to capture terminal state.
    this.terminal = new Terminal({
      cols,
      rows,
      scrollback: TERMINAL_SCROLLBACK_ROWS,
      allowProposedApi: true,
    });
    this.terminal.loadAddon(this.serializer);
  }

  /** Applies one output chunk and resolves after xterm has parsed it. */
  write(data: string): Promise<void> {
    this.writes = this.writes.then(() => new Promise<void>((resolve) => this.terminal.write(data, resolve)));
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
    let ansi = this.serializer.serialize(rows === undefined ? undefined : { scrollback: rows });
    while (
      Buffer.byteLength(ansi, 'utf8') > MAX_SNAPSHOT_BYTES &&
      (rows ?? TERMINAL_SCROLLBACK_ROWS) > 0
    ) {
      rows = Math.floor((rows ?? TERMINAL_SCROLLBACK_ROWS) / 2);
      ansi = this.serializer.serialize({ scrollback: rows });
    }
    if (Buffer.byteLength(ansi, 'utf8') > MAX_SNAPSHOT_BYTES) throw new Error(SNAPSHOT_TOO_LARGE_MESSAGE);
    return ansi;
  }

  dispose(): void {
    this.serializer.dispose();
    this.terminal.dispose();
  }
}
