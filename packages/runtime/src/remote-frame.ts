export const MAX_REMOTE_FRAME_BYTES = 8 * 1024 * 1024;

/** Preserves binary RPC results without relying on Node Buffer's JSON representation. */
export function serializeRemoteValue(value: unknown): string {
  return JSON.stringify(value, function (key, item) {
    const original = (this as Record<string, unknown>)[key];
    if (original instanceof Uint8Array)
      return { kind: 'relay.bytes', base64: Buffer.from(original).toString('base64') };
    return item;
  });
}

/** Only binary-result methods call this decoder; ordinary JSON records keep their exact meaning. */
export function decodeRemoteBytes(value: unknown): Uint8Array {
  const object = value as { kind?: unknown; base64?: unknown } | null;
  if (
    !object ||
    object.kind !== 'relay.bytes' ||
    typeof object.base64 !== 'string' ||
    Object.keys(object).length !== 2 ||
    object.base64.length > MAX_REMOTE_FRAME_BYTES ||
    !/^(?:[A-Za-z0-9+/]{4})*(?:[A-Za-z0-9+/]{2}==|[A-Za-z0-9+/]{3}=)?$/.test(object.base64)
  )
    throw new Error('Invalid remote binary result.');
  const bytes = Buffer.from(object.base64, 'base64');
  if (bytes.toString('base64') !== object.base64)
    throw new Error('Invalid remote binary encoding.');
  return new Uint8Array(bytes);
}

/** Length-prefixes UTF-8 JSON so shell banners and partial SSH reads cannot become RPC messages. */
export function encodeRemoteFrame(value: unknown): Buffer {
  const payload = Buffer.from(serializeRemoteValue(value), 'utf8');
  if (payload.length === 0 || payload.length > MAX_REMOTE_FRAME_BYTES)
    throw new Error('Remote frame exceeds its size limit.');
  const frame = Buffer.allocUnsafe(4 + payload.length);
  frame.writeUInt32BE(payload.length, 0);
  payload.copy(frame, 4);
  return frame;
}

/** Bounded incremental decoding; malformed framing permanently invalidates the channel. */
export class RemoteFrameDecoder {
  private header = Buffer.alloc(4);
  private headerUsed = 0;
  private payload: Buffer | undefined;
  private payloadUsed = 0;
  private failed = false;
  private readonly onFrame: (value: unknown) => void;

  constructor(onFrame: (value: unknown) => void) {
    this.onFrame = onFrame;
  }

  feed(bytes: Uint8Array): void {
    if (this.failed) throw new Error('Remote channel framing has failed.');
    let offset = 0;
    try {
      while (offset < bytes.length) {
        if (!this.payload) {
          const count = Math.min(4 - this.headerUsed, bytes.length - offset);
          this.header.set(bytes.subarray(offset, offset + count), this.headerUsed);
          this.headerUsed += count;
          offset += count;
          if (this.headerUsed < 4) continue;
          const length = this.header.readUInt32BE(0);
          if (length === 0 || length > MAX_REMOTE_FRAME_BYTES)
            throw new Error('Invalid remote frame length.');
          this.payload = Buffer.allocUnsafe(length);
          this.payloadUsed = 0;
        }
        const count = Math.min(this.payload.length - this.payloadUsed, bytes.length - offset);
        this.payload.set(bytes.subarray(offset, offset + count), this.payloadUsed);
        this.payloadUsed += count;
        offset += count;
        if (this.payloadUsed !== this.payload.length) continue;
        const value: unknown = JSON.parse(
          new TextDecoder('utf-8', { fatal: true }).decode(this.payload),
        );
        this.payload = undefined;
        this.payloadUsed = 0;
        this.headerUsed = 0;
        this.onFrame(value);
      }
    } catch (error) {
      this.failed = true;
      this.payload = undefined;
      throw error;
    }
  }

  end(): void {
    if (this.headerUsed !== 0 || this.payload) {
      this.failed = true;
      this.payload = undefined;
      throw new Error('Remote channel ended inside a frame.');
    }
  }
}
