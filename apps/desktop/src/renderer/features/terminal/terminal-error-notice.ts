export type TerminalErrorOperation =
  'connect' | 'display' | 'resize' | 'input' | 'copy' | 'paste' | 'clear' | 'session';

/** Orders operation outcomes within a terminal lifetime without exposing diagnostic codes. */
export class TerminalErrorNotice {
  private generation = 0;
  private sequence = 0;
  private sessionId: string | undefined;
  private notice: { operation: TerminalErrorOperation; sequence: number } | undefined;
  private successes = new Map<TerminalErrorOperation, number>();

  constructor(private readonly publish: (message: string | undefined) => void) {}

  begin(operation: TerminalErrorOperation) {
    const generation = this.generation;
    const sequence = ++this.sequence;
    return {
      succeed: () => {
        if (generation !== this.generation) return;
        this.successes.set(operation, Math.max(sequence, this.successes.get(operation) ?? 0));
        if (this.notice?.operation === operation && this.notice.sequence <= sequence) {
          this.notice = undefined;
          this.publish(undefined);
        }
      },
      fail: (message: string) => {
        if (generation !== this.generation || sequence <= (this.successes.get(operation) ?? 0))
          return;
        if (this.notice && this.notice.sequence > sequence) return;
        this.notice = { operation, sequence };
        this.publish(message);
      },
    };
  }

  /** A new session invalidates both old notices and callbacks still in flight. */
  setSession(sessionId: string | undefined): void {
    if (this.sessionId === sessionId) return;
    this.sessionId = sessionId;
    this.dismiss();
  }

  dismiss(): void {
    this.generation++;
    this.notice = undefined;
    this.successes.clear();
    this.publish(undefined);
  }
}
