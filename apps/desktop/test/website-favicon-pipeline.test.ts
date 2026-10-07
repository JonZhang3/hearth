import { EventEmitter } from 'node:events';
import type { MessagePortMain } from 'electron';
import { expect, test } from 'bun:test';
import { RuntimeClient } from '../src/main/runtime-client';
import { WebsiteFaviconCache } from '../../../packages/runtime/src/website-favicon';
import { WebsiteFaviconResources } from '../src/renderer/components/website-favicon-resource';
import type { WebsiteFaviconInputSchema } from '@hearth/contracts';
import type { z } from 'zod';

// Scale the queue and IPC deadlines down while exercising the actual client and resource code.
test('queued favicons survive waiting longer than an individual IPC request deadline', async () => {
  let fetches = 0;
  const cache = new WebsiteFaviconCache(
    (async () => {
      fetches++;
      await new Promise((resolve) => setTimeout(resolve, 25));
      return new Response(new Uint8Array([0, 0, 1, 0]), {
        headers: { 'content-type': 'image/x-icon' },
      });
    }) as typeof fetch,
    5,
  );
  class Port extends EventEmitter {
    start() {}
    close() {
      this.emit('close');
    }
    postMessage(request: { id: string; params: z.infer<typeof WebsiteFaviconInputSchema> }) {
      void cache
        .read(request.params.origin, request.params.rejectedUrls)
        .then((result) =>
          this.emit('message', { data: { kind: 'response', id: request.id, ok: true, result } }),
        );
    }
  }
  const client = new RuntimeClient(new Port() as unknown as MessagePortMain);
  const resources = new WebsiteFaviconResources(
    (origin, rejectedUrls) => client.request('website.favicon', { origin, rejectedUrls }, 40),
    async () => {},
    () => new Promise((resolve) => setTimeout(resolve, 1)),
  );
  const origins = Array.from({ length: 33 }, (_, index) => `https://site${index}.example`);
  const started = Date.now();
  try {
    await Promise.all(origins.map((origin) => resources.load(origin)));
    expect(Date.now() - started).toBeGreaterThan(40);
    expect(origins.every((origin) => !!resources.snapshot(origin))).toBe(true);
    expect(fetches).toBe(33);
  } finally {
    client.close();
  }
});

test('a corrupt conventional icon falls through to a base-relative icon on a large homepage', async () => {
  const calls: string[] = [];
  const cache = new WebsiteFaviconCache((async (input) => {
    const url = String(input);
    calls.push(url);
    if (url.endsWith('/favicon.ico'))
      return new Response('broken', { headers: { 'content-type': 'image/x-icon' } });
    if (url === 'https://example.com/') {
      const html =
        `<head><base href="/assets/"><link rel="icon" href="logo.ico"></head>` +
        'x'.repeat(300_000);
      return new Response(html, {
        headers: { 'content-type': 'text/html', 'content-length': String(html.length) },
      });
    }
    return new Response('valid', { headers: { 'content-type': 'image/x-icon' } });
  }) as typeof fetch);
  const resources = new WebsiteFaviconResources(
    (origin, rejectedUrls) => cache.read(origin, rejectedUrls),
    async (src) => {
      if (Buffer.from(src.split(',')[1]!, 'base64').toString() === 'broken')
        throw new Error('Undecodable icon');
    },
  );
  await resources.load('https://example.com');
  expect(resources.snapshot('https://example.com')).toBe('data:image/x-icon;base64,dmFsaWQ=');
  expect(calls).toEqual([
    'https://example.com/favicon.ico',
    'https://example.com/',
    'https://example.com/assets/logo.ico',
  ]);
});
