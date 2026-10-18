import { HearthRuntimeError } from '../errors.ts';

export const SIMULATOR_PROTOCOL_VERSION = 1;
export const SIMULATOR_FRAME_LIMITS: Readonly<Record<number, number>> = {
  1: 1024 * 1024,
  2: 32 * 1024 * 1024,
  3: 8 * 1024 * 1024,
};

/** Header length excludes the type byte. Parser retains at most one bounded incomplete frame. */
export class SimulatorFrameParser {
  private pending = Buffer.alloc(0);
  constructor(private readonly receive: (type: number, payload: Buffer) => void) {}

  push(chunk: Buffer): void {
    let offset = 0;
    while (offset < chunk.length) {
      const headerNeeded = Math.max(0, 5 - this.pending.length);
      if (headerNeeded) {
        const count = Math.min(headerNeeded, chunk.length - offset);
        this.pending = Buffer.concat([this.pending, chunk.subarray(offset, offset + count)]);
        offset += count;
        if (this.pending.length < 5) return;
      }
      const length = this.pending.readUInt32LE(0),
        type = this.pending[4]!;
      const limit = SIMULATOR_FRAME_LIMITS[type];
      if (!limit || length === 0 || length > limit) {
        this.pending = Buffer.alloc(0);
        throw new HearthRuntimeError('invalid_protocol', 'Invalid native frame envelope.');
      }
      const count = Math.min(length + 5 - this.pending.length, chunk.length - offset);
      if (count)
        this.pending = Buffer.concat([this.pending, chunk.subarray(offset, offset + count)]);
      offset += count;
      if (this.pending.length === length + 5) {
        const frame = this.pending;
        this.pending = Buffer.alloc(0);
        this.receive(type, frame.subarray(5));
      }
    }
  }
}

export function simulatorFrame(type: number, payload: Buffer): Buffer {
  if (!payload.length || payload.length > (SIMULATOR_FRAME_LIMITS[type] ?? 0))
    throw new HearthRuntimeError('invalid_protocol', 'Invalid native frame size.');
  const header = Buffer.alloc(5);
  header.writeUInt32LE(payload.length);
  header[4] = type;
  return Buffer.concat([header, payload]);
}
