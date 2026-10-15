import { expect, test } from 'bun:test';
import { readFile } from 'node:fs/promises';
import { createPiBridge } from './pi-bridge.ts';
import type { PiRpcClient } from './pi-rpc.ts';

test('Pi loopback bridge rejects unauthenticated requests and removes its private extension', async () => {
  let calls = 0;
  const bridge = await createPiBridge({
    installation: '/not-loaded',
    agentDir: '/not-loaded',
    bindings: [],
    executeTool: async () => {
      calls++;
    },
  });
  const source = await readFile(bridge.extension, 'utf8');
  const endpoint = JSON.parse(/const endpoint = ("[^"]+")/.exec(source)![1]!);
  try {
    const result = await fetch(`${endpoint}/tool`, {
      method: 'POST',
      body: JSON.stringify({ name: 'list_agents', input: {} }),
    });
    expect(result.status).toBe(403);
    expect(calls).toBe(0);
  } finally {
    await bridge.dispose();
  }
  await expect(readFile(bridge.extension)).rejects.toThrow();
});

test('Pi bridge reconstructs UTF-8 across result chunks and rejects out-of-order chunks', async () => {
  const bridge = await createPiBridge({
    installation: '/not-loaded',
    agentDir: '/not-loaded',
    bindings: [],
  });
  const source = await readFile(bridge.extension, 'utf8');
  const endpoint = JSON.parse(/const endpoint = ("[^"]+")/.exec(source)![1]!);
  const authorization = JSON.parse(/Authorization: ("[^"]+")/.exec(source)![1]!);
  const payload = { entries: [{ text: '中文😀 history' }] };
  const bytes = Buffer.from(JSON.stringify(payload));
  const boundary = bytes.indexOf(Buffer.from('中')) + 1;
  const post = (path: string, value: unknown) =>
    fetch(endpoint + path, {
      method: 'POST',
      headers: { Authorization: authorization },
      body: JSON.stringify(value),
    });
  const rpc = {
    async request(_type: string, input: { message: string }) {
      const id = input.message.split(' ')[1];
      const outOfOrder = await post('/result-chunk', {
        id,
        index: 1,
        data: bytes.toString('base64'),
      });
      expect(outOfOrder.status).toBe(400);
      for (const [index, chunk] of [
        bytes.subarray(0, boundary),
        bytes.subarray(boundary),
      ].entries())
        expect(
          (await post('/result-chunk', { id, index, data: chunk.toString('base64') })).ok,
        ).toBe(true);
      expect((await post('/result', { id, chunked: true })).ok).toBe(true);
      expect((await post('/result-chunk', { id: 'expired', index: 0, data: '' })).status).toBe(400);
      return { disposition: 'handled' };
    },
  } as unknown as PiRpcClient;
  try {
    expect(await bridge.request(rpc, 'history-read')).toEqual(payload);
  } finally {
    await bridge.dispose();
  }
});
