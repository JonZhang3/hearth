import { SimulatorTargetSchema } from '@hearth/contracts';
import type { SimulatorService } from '../../../packages/runtime/src/simulator/service';
import { annexBUnits } from '../../../packages/runtime/src/simulator/video';

interface StreamPort {
  postMessage(value: unknown): void;
  on(event: 'message' | 'close', listener: (value: any) => void): unknown;
  start(): void;
  close(): void;
}

/** Credit-limited preview transport. Dropped frames force recovery at a keyframe. */
export function connectSimulatorStream(
  service: SimulatorService,
  value: unknown,
  port: StreamPort,
): void {
  let stop: (() => Promise<void>) | undefined;
  let sequenceParameters: Buffer | undefined, pictureParameters: Buffer | undefined;
  let closed = false,
    credits = 2,
    needsKeyframe = true;
  const close = () => {
    if (closed) return;
    closed = true;
    void stop?.().catch(() => undefined);
    port.close();
  };
  port.on('close', close);
  port.on('message', (event) => {
    if (event.data === 'ack') credits = Math.min(2, credits + 1);
    else if (event.data === 'close') close();
  });
  port.start();
  const parsed = SimulatorTargetSchema.safeParse(value);
  if (!parsed.success) {
    close();
    return;
  }
  void service
    .openStream(
      parsed.data,
      (frame) => {
        if (closed) return;
        const units = annexBUnits(frame.data);
        const sps = units.find((unit) => (unit[0]! & 31) === 7);
        const pps = units.find((unit) => (unit[0]! & 31) === 8);
        // Cache configuration before dropping frames: a new recorder may send it
        // only once, including when a rotation changes its encoded dimensions.
        if (sps) sequenceParameters = Buffer.from(sps);
        if (pps) pictureParameters = Buffer.from(pps);
        const keyframe = units.some((unit) => (unit[0]! & 31) === 5);
        if (credits === 0) {
          needsKeyframe = true;
          return;
        }
        if (needsKeyframe && !keyframe) return;
        const reset = needsKeyframe;
        needsKeyframe = false;
        let data = frame.data;
        if (keyframe && (!sps || !pps) && sequenceParameters && pictureParameters) {
          const prefix = Buffer.from([0, 0, 0, 1]);
          const size = data.length + sequenceParameters.length + pictureParameters.length + 8;
          if (size > 8 * 1024 * 1024)
            throw new Error('H.264 recovery frame exceeded the preview limit.');
          data = Buffer.concat([prefix, sequenceParameters, prefix, pictureParameters, data], size);
        }
        credits--;
        port.postMessage({
          data: new Uint8Array(data),
          timestamp: frame.timestamp,
          keyframe,
          reset,
          generation: parsed.data.generation,
        });
      },
      (error) => {
        if (!closed) {
          port.postMessage({ error: error.message });
          close();
        }
      },
    )
    .then(
      (release) => {
        stop = release;
        if (closed) void release().catch(() => undefined);
      },
      (error: unknown) => {
        if (!closed) {
          port.postMessage({
            error: error instanceof Error ? error.message : 'Video connection failed.',
          });
          close();
        }
      },
    );
}
