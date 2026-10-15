import type { TerminalDataEvent } from '@hearth/contracts';

interface TerminalWriteTarget {
  write(data: string, callback: () => void): void;
}

/** Tracks snapshot generations and defers recovery requests while a clear owns the render boundary. */
export class TerminalOutputLifecycle {
  private currentGeneration = 0;
  private clearActive = false;
  private hydrationDeferred = false;

  get generation(): number {
    return this.currentGeneration;
  }

  get clearing(): boolean {
    return this.clearActive;
  }

  /** Starts a snapshot generation, or records that one is needed after the active clear. */
  beginHydration(): number | undefined {
    if (this.clearActive) {
      this.hydrationDeferred = true;
      return undefined;
    }
    this.currentGeneration += 1;
    return this.currentGeneration;
  }

  /** Invalidates every older snapshot before an asynchronous clear request leaves the Renderer. */
  beginClear(): number {
    this.currentGeneration += 1;
    this.clearActive = true;
    this.hydrationDeferred = false;
    return this.currentGeneration;
  }

  /** Records a snapshot request without allowing it to race the active clear. */
  requestHydration(): boolean {
    if (!this.clearActive) return true;
    this.hydrationDeferred = true;
    return false;
  }

  /** Releases the clear boundary and reports whether an authoritative snapshot must follow it. */
  finishClear(): boolean {
    const deferred = this.hydrationDeferred;
    this.clearActive = false;
    this.hydrationDeferred = false;
    return deferred;
  }

  /** Invalidates all asynchronous work when the session or Renderer lifecycle changes. */
  invalidate(): void {
    this.currentGeneration += 1;
    this.clearActive = false;
    this.hydrationDeferred = false;
  }

  /** Checks that an asynchronous completion still belongs to the active render generation. */
  isCurrent(generation: number): boolean {
    return generation === this.currentGeneration;
  }
}

/** Waits behind every xterm write already accepted by its FIFO parser. */
export function waitForTerminalWritesParsed(terminal: TerminalWriteTarget): Promise<void> {
  return new Promise<void>((resolve, reject) => {
    const timeout = setTimeout(() => reject(new Error('Terminal parser did not settle.')), 2000);
    try {
      terminal.write('', () => {
        clearTimeout(timeout);
        resolve();
      });
    } catch (reason) {
      clearTimeout(timeout);
      reject(reason);
    }
  });
}

/** Keeps one ordered copy of each event strictly newer than the authoritative clear boundary. */
export function terminalEventsAfterSequence(
  eventGroups: ReadonlyArray<ReadonlyArray<TerminalDataEvent>>,
  throughSequence: number,
): TerminalDataEvent[] {
  const bySequence = new Map<number, TerminalDataEvent>();
  for (const events of eventGroups) {
    for (const event of events) {
      if (event.sequence > throughSequence) bySequence.set(event.sequence, event);
    }
  }
  return [...bySequence.values()].sort((left, right) => left.sequence - right.sequence);
}

/** Detects whether queued live events can be replayed without requiring a new snapshot. */
export function hasTerminalSequenceGap(
  events: ReadonlyArray<TerminalDataEvent>,
  throughSequence: number,
): boolean {
  let expectedSequence = throughSequence + 1;
  for (const event of events) {
    if (event.sequence <= throughSequence) continue;
    if (event.sequence !== expectedSequence) return true;
    expectedSequence += 1;
  }
  return false;
}
