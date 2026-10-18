import { test, expect } from 'bun:test';
import { SimulatorFrameParser, simulatorFrame } from './protocol';
import { annexBUnits, isH264Keyframe, H264AccessUnits } from './video';
import { pngDimensions } from './command';

test('partial headers, payloads and combined frames retain message boundaries', () => {
  const messages: string[] = [];
  const parser = new SimulatorFrameParser((type, value) =>
    messages.push(`${type}:${value.toString()}`),
  );
  const combined = Buffer.concat([
    simulatorFrame(1, Buffer.from('hello')),
    simulatorFrame(3, Buffer.from('video')),
  ]);
  for (const byte of combined.subarray(0, 8)) parser.push(Buffer.from([byte]));
  parser.push(combined.subarray(8));
  expect(messages).toEqual(['1:hello', '3:video']);
});

test('oversized payload is rejected from the header before allocation', () => {
  const parser = new SimulatorFrameParser(() => {
    throw new Error('unreachable');
  });
  const header = Buffer.alloc(5);
  header.writeUInt32LE(0xffffffff);
  header[4] = 1;
  expect(() => parser.push(header)).toThrow('Invalid native frame envelope');
});

test('H264 parsing handles both start codes and requires an IDR for recovery', () => {
  const bytes = Uint8Array.from([0, 0, 0, 1, 0x67, 0x64, 0, 0x28, 0, 0, 1, 0x65, 0x88]);
  expect(annexBUnits(bytes).map((unit) => unit[0])).toEqual([0x67, 0x65]);
  expect(isH264Keyframe(bytes)).toBe(true);
  expect(isH264Keyframe(Uint8Array.from([0, 0, 1, 0x41, 0x88]))).toBe(false);
});

test('PNG validation rejects non-images and unsafe dimensions', () => {
  expect(() => pngDimensions(Buffer.from('not an image'))).toThrow('valid PNG');
  const data = Buffer.alloc(33);
  Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]).copy(data);
  data.write('IHDR', 12);
  data.writeUInt32BE(100, 16);
  data.writeUInt32BE(200, 20);
  expect(pngDimensions(data)).toEqual({ width: 100, height: 200 });
  data.writeUInt32BE(0xffffffff, 16);
  expect(() => pngDimensions(data)).toThrow('dimensions');
});

test('adb access units survive every byte boundary and retain parameter sets', () => {
  const stream = Buffer.from([
    0, 0, 0, 1, 0x67, 0x64, 0, 0x28, 0, 0, 1, 0x68, 0x80, 0, 0, 1, 0x65, 0x80, 0x11, 0, 0, 1, 0x65,
    0x40, 0x22, 0, 0, 0, 1, 0x41, 0x80, 0x33,
  ]);
  for (let split = 0; split <= stream.length; split++) {
    const frames: Buffer[] = [];
    const parser = new H264AccessUnits((frame) => frames.push(frame));
    parser.push(stream.subarray(0, split));
    parser.push(stream.subarray(split));
    parser.finish();
    expect(frames.map((frame) => annexBUnits(frame).map((unit) => unit[0]))).toEqual([
      [0x67, 0x68, 0x65, 0x65],
      [0x41],
    ]);
    expect(Buffer.concat(frames)).toEqual(stream);
  }
});
