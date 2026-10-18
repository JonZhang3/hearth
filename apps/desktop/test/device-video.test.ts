import { expect, test } from 'bun:test';
import { connectDeviceVideo } from '../src/renderer/features/simulator/device-video';

function fixture(protocol = 'file:', origin = 'file://') {
  const previous = ['window', 'VideoDecoder', 'EncodedVideoChunk'].map(
    (key) => [key, Object.getOwnPropertyDescriptor(globalThis, key)] as const,
  );
  let receive: (event: any) => void = () => {};
  let token = '';
  const decoded: any[] = [];
  const failures: string[] = [];
  let starts = 0,
    resets = 0;
  const window = {
    location: { protocol, origin },
    setTimeout,
    addEventListener: (_: string, listener: any) => {
      receive = listener;
    },
    removeEventListener() {},
    hearth: {
      simulator: {
        openStream: async (_: unknown, value: string) => {
          token = value;
        },
        closeStream: async () => {},
      },
    },
  };
  const port = {
    onmessage: undefined as ((event: any) => void) | undefined,
    addEventListener() {},
    postMessage() {},
    close() {},
    start() {
      starts++;
    },
  };
  class Decoder {
    state = 'unconfigured';
    decodeQueueSize = 0;
    configure() {
      this.state = 'configured';
    }
    reset() {
      resets++;
      this.state = 'unconfigured';
    }
    decode(chunk: any) {
      decoded.push(chunk);
    }
    close() {
      this.state = 'closed';
    }
  }
  Object.defineProperties(globalThis, {
    window: { configurable: true, value: window },
    VideoDecoder: { configurable: true, value: Decoder },
    EncodedVideoChunk: {
      configurable: true,
      value: class {
        constructor(value: any) {
          Object.assign(this, value);
        }
      },
    },
  });
  const cleanup = connectDeviceVideo(
    { threadId: 'test' as any, deviceId: 'test', generation: 1 },
    {} as HTMLCanvasElement,
    () => {},
    (message) => failures.push(message),
  );
  return {
    decoded,
    failures,
    stats: () => ({ starts, resets }),
    deliver(origin: string, source: unknown = window, messageToken = token) {
      receive({
        source,
        origin,
        data: { type: 'hearth:simulator:port', token: messageToken },
        ports: [port],
      });
    },
    frame(data: number[], reset: boolean) {
      port.onmessage?.({
        data: { data: Uint8Array.from(data), keyframe: true, reset, generation: 1, timestamp: 1 },
      });
    },
    close() {
      cleanup();
      for (const [key, descriptor] of previous)
        if (descriptor) Object.defineProperty(globalThis, key, descriptor);
        else Reflect.deleteProperty(globalThis, key);
    },
  };
}

test('file pages accept opaque origins only from the same window with the matching token', () => {
  const f = fixture();
  try {
    f.deliver('null', {});
    f.deliver('null', undefined, 'wrong-token');
    f.deliver('https://untrusted.example');
    expect(f.stats().starts).toBe(0);
    f.deliver('null');
    expect(f.stats().starts).toBe(1);
  } finally {
    f.close();
  }
});

test('development pages still require their exact origin', () => {
  const f = fixture('http:', 'http://localhost:5173');
  try {
    f.deliver('null');
    f.deliver('http://localhost:5174');
    expect(f.stats().starts).toBe(0);
    f.deliver('http://localhost:5173');
    expect(f.stats().starts).toBe(1);
  } finally {
    f.close();
  }
});

test('recovery IDRs carry cached SPS/PPS after a decoder reset', () => {
  const f = fixture();
  try {
    f.deliver('null');
    const headers = [0, 0, 0, 1, 0x67, 0x64, 0, 0x28, 0, 0, 0, 1, 0x68, 0x80];
    const idr = [0, 0, 0, 1, 0x65, 0x80];
    f.frame([...headers, ...idr], true);
    f.frame(idr, true);
    expect(f.stats().resets).toBe(1);
    expect(f.decoded).toHaveLength(2);
    expect([...f.decoded[1].data]).toEqual([...headers, ...idr]);
    expect(f.failures).toEqual([]);
  } finally {
    f.close();
  }
});
