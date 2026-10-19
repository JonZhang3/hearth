import { EventEmitter } from 'node:events';
import type { MessagePortMain } from 'electron';
import { expect, test } from 'bun:test';
import { RuntimeClient } from '../src/main/runtime-client';
import { WebsiteTitleCache } from '../../../packages/runtime/src/website-title';
import { WebsiteTitleResources } from '../src/renderer/components/website-title-resource';

test('queued page titles survive an individual IPC deadline without dropping the URL lookup', async () => {
  let requests = 0;
  const cache = new WebsiteTitleCache(async (url) => {
    requests++;
    await new Promise((resolve) => setTimeout(resolve, 20));
    return new Response(`<head><title>Page ${url.searchParams.get('file')}</title></head>`, {
      headers: { 'content-type': 'text/html' },
    });
  }, 1);
  class Port extends EventEmitter {
    start() {}
    close() {
      this.emit('close');
    }
    postMessage(request: { id: string; params: { url: string } }) {
      void cache.read(request.params.url).then((result) => {
        this.emit('message', { data: { kind: 'response', id: request.id, ok: true, result } });
      });
    }
  }
  const client = new RuntimeClient(new Port() as unknown as MessagePortMain);
  const resources = new WebsiteTitleResources(
    (url) => client.request('website.title', { url }, 15),
    () => new Promise((resolve) => setTimeout(resolve, 1)),
  );
  const urls = Array.from({ length: 12 }, (_, index) => `https://example.com/design?file=${index}`);
  try {
    await Promise.all(urls.map((url) => resources.load(url)));
    expect(requests).toBe(12);
    expect(urls.map((url) => resources.snapshot(url))).toEqual(
      urls.map((_, index) => ({ title: `Page ${index}`, loading: false })),
    );
  } finally {
    client.close();
  }
});
