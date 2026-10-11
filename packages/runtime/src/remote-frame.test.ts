import { describe, expect, test } from 'bun:test';
import { encodeRemoteFrame, MAX_REMOTE_FRAME_BYTES, RemoteFrameDecoder } from './remote-frame.ts';

describe('remote frame transport', () => {
  test('decodes every byte boundary and adjacent frames with multibyte text', () => {
    const messages = [{ input: '远端\n🍀' }, { result: [1, 2, 3] }];
    const frames = Buffer.concat(messages.map(encodeRemoteFrame));
    for (let split = 0; split <= frames.length; split++) {
      const received: unknown[] = [];
      const decoder = new RemoteFrameDecoder((value) => received.push(value));
      decoder.feed(frames.subarray(0, split));
      decoder.feed(frames.subarray(split));
      decoder.end();
      expect(received).toEqual(messages);
    }
  });
  test('rejects excessive lengths before allocating and never resumes a malformed channel', () => {
    const decoder = new RemoteFrameDecoder(() => {
      throw new Error('Unexpected frame.');
    });
    const header = Buffer.alloc(4);
    header.writeUInt32BE(MAX_REMOTE_FRAME_BYTES + 1);
    expect(() => decoder.feed(header)).toThrow('length');
    expect(() => decoder.feed(encodeRemoteFrame({ ok: true }))).toThrow('failed');
  });
  test('rejects truncated frames, invalid JSON, and invalid UTF-8', () => {
    for (const payload of [Buffer.from('{'), Buffer.from([0xff])]) {
      const header = Buffer.alloc(4);
      header.writeUInt32BE(payload.length);
      expect(() =>
        new RemoteFrameDecoder(() => {}).feed(Buffer.concat([header, payload])),
      ).toThrow();
    }
    const decoder = new RemoteFrameDecoder(() => {});
    decoder.feed(encodeRemoteFrame({ input: 'hello' }).subarray(0, 6));
    expect(() => decoder.end()).toThrow('inside');
  });
});
