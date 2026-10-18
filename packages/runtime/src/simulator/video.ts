import { annexBUnits } from '@hearth/core';
export { annexBUnits };

export function isH264Keyframe(data: Uint8Array): boolean {
  return annexBUnits(data).some((unit) => (unit[0]! & 31) === 5);
}

/** Incremental Annex B parser for adb, whose pipe chunks have no relationship to frame boundaries. */
export class H264AccessUnits {
  private pending = Buffer.alloc(0);
  private frame: Buffer[] = [];
  private frameBytes = 0;
  private hasSlice = false;
  constructor(private readonly receive: (data: Buffer) => void) {}
  push(chunk: Buffer): void {
    if (this.pending.length + chunk.length > 8 * 1024 * 1024)
      throw new Error('H.264 access unit exceeded the preview limit.');
    this.pending = Buffer.concat([this.pending, chunk]);
    const starts: number[] = [];
    for (let i = 0; i + 2 < this.pending.length; i++) {
      if (this.pending[i] || this.pending[i + 1]) continue;
      if (this.pending[i + 2] === 1) {
        starts.push(i);
        i += 2;
      } else if (this.pending[i + 2] === 0 && this.pending[i + 3] === 1) {
        starts.push(i);
        i += 3;
      }
    }
    for (let i = 0; i + 1 < starts.length; i++)
      this.unit(this.pending.subarray(starts[i], starts[i + 1]));
    if (starts.length > 1) this.pending = Buffer.from(this.pending.subarray(starts.at(-1)!));
  }
  finish(): void {
    if (this.pending.length) this.unit(this.pending);
    this.pending = Buffer.alloc(0);
    this.flush();
  }
  private flush(): void {
    if (this.hasSlice) this.receive(Buffer.concat(this.frame));
    this.frame = [];
    this.frameBytes = 0;
    this.hasSlice = false;
  }
  private unit(data: Buffer): void {
    const unit = annexBUnits(data)[0];
    if (!unit?.length) return;
    const type = unit[0]! & 31;
    // first_mb_in_slice == 0 has the Exp-Golomb code '1', the leading bit after the NAL header.
    const firstSlice = (type === 1 || type === 5) && !!(unit[1]! & 0x80);
    if (this.hasSlice && (firstSlice || type === 9 || type === 7 || type === 8)) this.flush();
    this.frameBytes += data.length;
    if (this.frameBytes > 8 * 1024 * 1024)
      throw new Error('H.264 frame exceeded the preview limit.');
    this.frame.push(Buffer.from(data));
    if (type === 1 || type === 5) this.hasSlice = true;
  }
}
