import { terminalTrace } from './terminal-diagnostics';
import type {
  TerminalDataEvent,
  TerminalSessionId,
  TerminalSnapshotRequiredEvent,
} from '@hearth/contracts';

const MAX_EVENT_BYTES = 64 * 1024;
const MAX_IN_FLIGHT_BYTES = 256 * 1024;
const PAUSE_PENDING_BYTES = 1024 * 1024;
const RESUME_PENDING_BYTES = 256 * 1024;
const HARD_PENDING_BYTES = 2 * 1024 * 1024;

interface OutputChunk {
  sequence: number;
  data: string;
  bytes: number;
}

interface TerminalOutputFlowOptions {
  sessionId: TerminalSessionId;
  publishData(event: TerminalDataEvent): void;
  requireSnapshot(event: TerminalSnapshotRequiredEvent): void;
  pauseProducer(): void;
  resumeProducer(): void;
}

/** Splits PTY output at UTF-8 boundaries; small chunks avoid a per-character copy. */
export function splitTerminalOutput(value: string): string[] {
  if (Buffer.byteLength(value, 'utf8') <= MAX_EVENT_BYTES) return value ? [value] : [];
  const chunks: string[] = [];
  let current = '';
  let bytes = 0;
  for (const character of value) {
    const characterBytes = Buffer.byteLength(character, 'utf8');
    if (bytes + characterBytes > MAX_EVENT_BYTES && current) {
      chunks.push(current);
      current = '';
      bytes = 0;
    }
    current += character;
    bytes += characterBytes;
  }
  if (current) chunks.push(current);
  return chunks;
}

/** Applies per-session sequence and credit rules before output enters the Runtime event bus. */
export class TerminalOutputFlow {
  private readonly pending: OutputChunk[] = [];
  private readonly inFlight = new Map<number, number>();
  private nextSequence = 1;
  private pendingBytes = 0;
  private queuedBytes = 0;
  private inFlightBytes = 0;
  private acknowledgedSequence = 0;
  private acknowledgedProcessedBytes = 0;
  private visible = true;
  private hiddenAtSequence: number | null = null;
  private producerPaused = false;

  constructor(private readonly options: TerminalOutputFlowOptions) {}

  get latestSequence(): number {
    return this.nextSequence - 1;
  }

  /** Accounts for PTY output before asynchronous model work can delay normal flow control. */
  reserve(data: string): number {
    const bytes = Buffer.byteLength(data, 'utf8');
    this.queuedBytes += bytes;
    this.updateProducerState();
    return bytes;
  }

  /** Moves one queued reservation into the ordered Renderer output flow. */
  commit(data: string, reservedBytes: number): void {
    this.releaseReservation(reservedBytes);
    this.ingest(data);
  }

  /** Releases a reservation when its queued model mutation fails. */
  release(reservedBytes: number): void {
    this.releaseReservation(reservedBytes);
    this.updateProducerState();
  }

  ingest(data: string): void {
    for (const part of splitTerminalOutput(data)) {
      const bytes = Buffer.byteLength(part, 'utf8');
      this.pending.push({ sequence: this.nextSequence++, data: part, bytes });
      this.pendingBytes += bytes;
    }
    if (this.pendingBytes > HARD_PENDING_BYTES) {
      this.pending.length = 0;
      this.pendingBytes = 0;
      this.requestSnapshot('queue-overflow');
    }
    this.updateProducerState();
    this.flush();
  }

  acknowledge(throughSequence: number, processedBytes: number): void {
    if (
      throughSequence < this.acknowledgedSequence ||
      processedBytes < this.acknowledgedProcessedBytes
    )
      return;
    this.acknowledgedSequence = throughSequence;
    this.acknowledgedProcessedBytes = processedBytes;
    for (const [sequence, bytes] of this.inFlight) {
      if (sequence > throughSequence) continue;
      this.inFlight.delete(sequence);
      this.inFlightBytes -= bytes;
    }
    while (this.pending[0] && this.pending[0].sequence <= throughSequence) {
      this.pendingBytes -= this.pending.shift()!.bytes;
    }
    this.updateProducerState();
    this.flush();
  }

  /** Discards output already emitted before a user-requested screen clear. */
  clear(): number {
    this.pending.length = 0;
    this.pendingBytes = 0;
    this.inFlight.clear();
    this.inFlightBytes = 0;
    this.acknowledgedSequence = this.latestSequence;
    this.updateProducerState();
    return this.latestSequence;
  }

  setVisibility(visible: boolean): void {
    if (this.visible === visible) return;
    this.visible = visible;
    if (!visible) {
      this.hiddenAtSequence = this.latestSequence;
      return;
    }
    const hiddenAtSequence = this.hiddenAtSequence;
    this.hiddenAtSequence = null;
    if (hiddenAtSequence === this.latestSequence) {
      this.flush();
      return;
    }
    this.pending.length = 0;
    this.pendingBytes = 0;
    this.inFlight.clear();
    this.inFlightBytes = 0;
    this.requestSnapshot('became-visible');
    this.updateProducerState();
  }

  private flush(): void {
    if (!this.visible) return;
    while (this.pending.length > 0) {
      const chunk = this.pending[0]!;
      if (this.inFlightBytes + chunk.bytes > MAX_IN_FLIGHT_BYTES) break;
      this.pending.shift();
      this.pendingBytes -= chunk.bytes;
      this.inFlight.set(chunk.sequence, chunk.bytes);
      this.inFlightBytes += chunk.bytes;
      terminalTrace?.record('output-published', {
        sessionId: this.options.sessionId,
        sequence: chunk.sequence,
        bytes: chunk.bytes,
        pending: this.pendingBytes + this.queuedBytes,
      });
      this.options.publishData({
        eventId: crypto.randomUUID(),
        createdAt: new Date().toISOString(),
        type: 'terminal.data',
        sessionId: this.options.sessionId,
        sequence: chunk.sequence,
        data: chunk.data,
        byteLength: chunk.bytes,
      });
    }
    this.updateProducerState();
  }

  private requestSnapshot(reason: TerminalSnapshotRequiredEvent['reason']): void {
    terminalTrace?.record('snapshot-required', {
      sessionId: this.options.sessionId,
      sequence: this.latestSequence,
    });
    this.options.requireSnapshot({
      eventId: crypto.randomUUID(),
      createdAt: new Date().toISOString(),
      type: 'terminal.snapshotRequired',
      sessionId: this.options.sessionId,
      reason,
      latestSequence: this.latestSequence,
    });
  }

  private updateProducerState(): void {
    const retainedBytes = this.queuedBytes + this.pendingBytes;
    if (!this.producerPaused && retainedBytes >= PAUSE_PENDING_BYTES) {
      terminalTrace?.record('producer-paused', {
        sessionId: this.options.sessionId,
        pending: retainedBytes,
      });
      this.producerPaused = true;
      this.options.pauseProducer();
    } else if (this.producerPaused && retainedBytes <= RESUME_PENDING_BYTES) {
      terminalTrace?.record('producer-resumed', {
        sessionId: this.options.sessionId,
        pending: retainedBytes,
      });
      this.producerPaused = false;
      this.options.resumeProducer();
    }
  }

  private releaseReservation(reservedBytes: number): void {
    this.queuedBytes = Math.max(0, this.queuedBytes - reservedBytes);
  }
}
