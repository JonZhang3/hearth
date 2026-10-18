import type { SimulatorTarget } from '@hearth/contracts';
import { annexBUnits } from '@hearth/core';

/** Owns decoding independently of React; only connection state and dimensions cross into UI state. */
export function connectDeviceVideo(
  target: SimulatorTarget,
  canvas: HTMLCanvasElement,
  ready: (width: number, height: number) => void,
  failed: (message: string) => void,
): () => void {
  const token = crypto.randomUUID();
  let disposed = false,
    port: MessagePort | undefined,
    decoder: VideoDecoder | undefined;
  let codec = '',
    awaitingKey = true,
    lastWidth = 0,
    lastHeight = 0;
  let sequenceParameters: Uint8Array | undefined, pictureParameters: Uint8Array | undefined;
  const timer = window.setTimeout(
    () => fail('The device did not produce a video frame. Reconnect to retry.'),
    30_000,
  );
  function fail(message: string) {
    if (!disposed) {
      failed(message);
      cleanup();
    }
  }
  function cleanup() {
    if (disposed) return;
    disposed = true;
    clearTimeout(timer);
    void window.hearth.simulator.closeStream(token).catch(() => undefined);
    window.removeEventListener('message', receive);
    port?.postMessage('close');
    port?.close();
    if (decoder && decoder.state !== 'closed') decoder.close();
  }
  function receive(event: MessageEvent) {
    if (
      event.source !== window ||
      event.origin !== (window.location.protocol === 'file:' ? 'null' : window.location.origin) ||
      event.data?.type !== 'hearth:simulator:port' ||
      event.data.token !== token ||
      !event.ports[0]
    )
      return;
    port = event.ports[0];
    port.onmessage = (message) => {
      if (disposed) return;
      const packet = message.data;
      if (packet?.error) {
        fail(String(packet.error));
        return;
      }
      try {
        if (
          packet?.generation !== target.generation ||
          !(packet.data instanceof Uint8Array) ||
          packet.data.byteLength > 8 * 1024 * 1024 ||
          !Number.isSafeInteger(packet.timestamp)
        )
          throw new Error('Invalid video frame.');
        let data = packet.data as Uint8Array;
        const nalUnits = annexBUnits(data);
        const sps = nalUnits.find((unit) => (unit[0]! & 31) === 7);
        const pps = nalUnits.find((unit) => (unit[0]! & 31) === 8);
        if (sps) sequenceParameters = sps.slice();
        if (pps) pictureParameters = pps.slice();
        const nextCodec =
          sps && sps.length >= 4
            ? `avc1.${[...sps.slice(1, 4)].map((value) => value.toString(16).padStart(2, '0')).join('')}`
            : codec;
        if (!nextCodec) return;
        if (packet.reset || nextCodec !== codec || decoder?.state !== 'configured') {
          if (decoder?.state === 'configured') decoder.reset();
          codec = nextCodec;
          awaitingKey = true;
          decoder?.configure({
            codec,
            optimizeForLatency: true,
            hardwareAcceleration: 'prefer-hardware',
          });
        }
        if (decoder!.decodeQueueSize >= 2) {
          awaitingKey = true;
          return;
        }
        if (awaitingKey && !packet.keyframe) return;
        if (packet.keyframe) {
          // Annex B recovery frames need parameter sets after decoder.reset(), even
          // when the encoder emitted them only at the beginning of the recording.
          if (!sequenceParameters || !pictureParameters) return;
          const missing = !sps || !pps ? [sequenceParameters, pictureParameters] : [];
          if (missing.length) {
            const complete = new Uint8Array(
              data.length + missing.reduce((length, unit) => length + 4 + unit.length, 0),
            );
            let offset = 0;
            for (const unit of missing) {
              complete.set([0, 0, 0, 1], offset);
              complete.set(unit, offset + 4);
              offset += 4 + unit.length;
            }
            complete.set(data, offset);
            data = complete;
          }
        }
        awaitingKey = false;
        decoder!.decode(
          new EncodedVideoChunk({
            type: packet.keyframe ? 'key' : 'delta',
            timestamp: packet.timestamp,
            data,
          }),
        );
      } catch (error) {
        fail(error instanceof Error ? error.message : 'Video decoding failed.');
      } finally {
        if (!disposed) port?.postMessage('ack');
      }
    };
    port.addEventListener('close', () => fail('The video connection closed.'));
    port.onmessageerror = () => fail('The video connection failed.');
    port.start();
  }
  if (typeof VideoDecoder === 'undefined') {
    queueMicrotask(() => fail('H.264 decoding is unavailable in this environment.'));
    return cleanup;
  }
  decoder = new VideoDecoder({
    output: (frame) => {
      try {
        if (disposed) return;
        if (frame.displayWidth !== lastWidth || frame.displayHeight !== lastHeight) {
          lastWidth = frame.displayWidth;
          lastHeight = frame.displayHeight;
          canvas.width = lastWidth;
          canvas.height = lastHeight;
          ready(lastWidth, lastHeight);
        }
        canvas
          .getContext('2d', { alpha: false })
          ?.drawImage(frame, 0, 0, canvas.width, canvas.height);
        clearTimeout(timer);
      } finally {
        frame.close();
      }
    },
    error: (error) => fail(error.message),
  });
  window.addEventListener('message', receive);
  void window.hearth.simulator
    .openStream(target, token)
    .catch((error: unknown) =>
      fail(error instanceof Error ? error.message : 'The video connection failed.'),
    );
  return cleanup;
}
