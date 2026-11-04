import { describe, expect, test } from 'bun:test';
import { WebsiteFaviconInputSchema } from '@hearth/contracts';
import { WebsiteFaviconCache } from './website-favicon';

const image = () =>
  new Response(new Uint8Array([0, 0, 1, 0]), { headers: { 'content-type': 'image/x-icon' } });
const missing = () => new Response('', { status: 404 });

function fixture(handler: (url: string, init?: RequestInit) => Response | Promise<Response>) {
  const calls: string[] = [];
  const cache = new WebsiteFaviconCache(((url, init) => {
    calls.push(String(url));
    return Promise.resolve(handler(String(url), init));
  }) as typeof fetch);
  return { cache, calls };
}

describe('website favicons', () => {
  test('rejects non-website URLs, credentials and message paths at the contract boundary', async () => {
    const { cache, calls } = fixture(() => image());
    for (const origin of [
      'file:///tmp/icon',
      'javascript:alert(1)',
      'https://user:secret@example.com',
      'https://example.com/private?token=secret',
      'https://example.com/',
    ]) {
      expect(WebsiteFaviconInputSchema.safeParse({ origin }).success).toBe(false);
      expect(await cache.read(origin)).toBeNull();
    }
    expect(calls).toHaveLength(0);
    expect(WebsiteFaviconInputSchema.safeParse({ origin: 'http://localhost:3000' }).success).toBe(
      true,
    );
  });

  test('rejects oversized, empty and non-image responses', async () => {
    for (const response of [
      new Response(new Uint8Array(256 * 1024 + 1), { headers: { 'content-type': 'image/png' } }),
      new Response('x', { headers: { 'content-type': 'image/png', 'content-length': '9999999' } }),
      new Response('', { headers: { 'content-type': 'image/png' } }),
      new Response('not an image', { headers: { 'content-type': 'text/plain' } }),
    ]) {
      const { cache } = fixture((url) => (url.endsWith('/favicon.ico') ? response : missing()));
      expect(await cache.read('https://example.com')).toBeNull();
    }
  });

  test('validates every redirect and bounds redirect loops', async () => {
    for (const location of ['file:///tmp/icon', 'https://user:secret@example.com/icon', '/loop']) {
      const { cache, calls } = fixture(
        () => new Response('', { status: 302, headers: { location } }),
      );
      expect(await cache.read('https://example.com')).toBeNull();
      expect(calls.length).toBeLessThanOrEqual(8);
      expect(calls.every((url) => url.startsWith('https://example.com/'))).toBe(true);
    }
  });
});
