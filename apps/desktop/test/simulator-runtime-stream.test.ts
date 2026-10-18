import { expect, test } from 'bun:test';
import { EventEmitter } from 'node:events';
import { connectSimulatorStream } from '../src/simulator-runtime-stream';
import { annexBUnits } from '../../../packages/runtime/src/simulator/video';
import type { SimulatorService } from '../../../packages/runtime/src/simulator/service';
import type { SimulatorVideoFrame } from '../../../packages/runtime/src/simulator/native-client';

test('recovery uses configuration from a dropped frame after the encoder changes size', async () => {
  let deliver!: (frame: SimulatorVideoFrame) => void;
  let released = 0;
  const service = {
    openStream: async (_target: unknown, frame: typeof deliver) => {
      deliver = frame;
      return async () => {
        released++;
      };
    },
  } as unknown as SimulatorService;
  const packets: Array<{ data: Uint8Array; reset: boolean }> = [];
  class Port extends EventEmitter {
    start() {}
    close() {}
    postMessage(packet: (typeof packets)[number]) {
      packets.push(packet);
    }
  }
  const port = new Port();
  connectSimulatorStream(service, { threadId: 'test', deviceId: 'test', generation: 1 }, port);
  await Promise.resolve();
  const oldSps = [0x67, 0x64, 0, 0x28, 1],
    newSps = [0x67, 0x64, 0, 0x28, 2];
  const oldPps = [0x68, 1],
    newPps = [0x68, 2];
  const unit = (...units: number[][]) =>
    Buffer.from(units.flatMap((bytes) => [0, 0, 0, 1, ...bytes]));
  const send = (data: Buffer) => deliver({ data, timestamp: 1 });
  try {
    send(unit(oldSps, oldPps, [0x65, 0x80]));
    send(unit([0x41, 0x80]));
    // The new segment's only configuration-bearing frame is lost to backpressure.
    send(unit(newSps, newPps, [0x65, 0x80]));
    expect(packets).toHaveLength(2);
    port.emit('message', { data: 'ack' });
    send(unit([0x65, 0x80]));
    expect(packets[2]!.reset).toBe(true);
    expect(annexBUnits(packets[2]!.data).map((bytes) => [...bytes])).toEqual([
      newSps,
      newPps,
      [0x65, 0x80],
    ]);
    port.emit('message', { data: 'ack' });
    send(unit(newSps, newPps, [0x65, 0x80]));
    expect(annexBUnits(packets[3]!.data)).toHaveLength(3);
  } finally {
    port.emit('close');
    await Promise.resolve();
    expect(released).toBe(1);
  }
});
