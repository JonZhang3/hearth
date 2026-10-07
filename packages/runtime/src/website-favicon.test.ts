import { describe, expect, test } from 'bun:test';
import { WebsiteFaviconInputSchema, WebsiteFaviconResultSchema } from '@hearth/contracts';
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
  test('deduplicates concurrent reads and caches bounded image data', async () => {
    const { cache, calls } = fixture((_url, init) => {
      expect(init?.credentials).toBe('omit');
      expect(init?.redirect).toBe('manual');
      expect(init?.signal).toBeInstanceOf(AbortSignal);
      return image();
    });
    const [first, second] = await Promise.all([
      cache.read('https://example.com'),
      cache.read('https://example.com'),
    ]);
    expect(first).toEqual({
      url: 'https://example.com/favicon.ico',
      dataUrl: 'data:image/x-icon;base64,AAABAA==',
    });
    expect(second).toBe(first);
    expect(WebsiteFaviconResultSchema.parse(first)).toEqual(first);
    expect(await cache.read('https://example.com')).toBe(first);
    expect(calls).toEqual(['https://example.com/favicon.ico']);
  });

  test('discovers relative and CDN icon metadata when the conventional icon is missing', async () => {
    const { cache, calls } = fixture((url) => {
      if (url.endsWith('/favicon.ico')) return missing();
      if (url === 'https://example.com/')
        return new Response('', { status: 302, headers: { location: '/home' } });
      if (url.endsWith('/home'))
        return new Response(
          `<link rel="stylesheet" href="/style.css"><link REL='shortcut icon' href='/missing.png'><link rel=icon href='https://cdn.example.com/logo.png?a=1&amp;b=2'>`,
          { headers: { 'content-type': 'text/html' } },
        );
      return url.includes('cdn.example.com') ? image() : missing();
    });
    expect(await cache.read('https://example.com')).not.toBeNull();
    expect(calls).toEqual([
      'https://example.com/favicon.ico',
      'https://example.com/',
      'https://example.com/home',
      'https://example.com/missing.png',
      'https://cdn.example.com/logo.png?a=1&b=2',
    ]);
  });

  test('falls back for unavailable websites and caches failures', async () => {
    const { cache, calls } = fixture(() => {
      throw new Error('Offline');
    });
    expect(await cache.read('https://example.com')).toBeNull();
    const count = calls.length;
    expect(await cache.read('https://example.com')).toBeNull();
    expect(calls).toHaveLength(count);
  });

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

  test('queues more than eight different origins without dropping favicons', async () => {
    let active = 0;
    let peak = 0;
    const { cache } = fixture(async () => {
      active++;
      peak = Math.max(peak, active);
      await new Promise((resolve) => setTimeout(resolve, 5));
      active--;
      return image();
    });
    const results = await Promise.all(
      Array.from({ length: 12 }, (_, index) => cache.read(`https://site${index}.example.com`)),
    );
    expect(results.every(Boolean)).toBe(true);
    expect(peak).toBe(8);
  });
  test('discovers icons from a bounded prefix of an oversized homepage', async () => {
    let cancelled = false;
    const html = `<head><link rel="icon" href="/icon.ico"></head>` + 'x'.repeat(300_000);
    const { cache, calls } = fixture((url) => {
      if (url.endsWith('/favicon.ico')) return missing();
      if (url.endsWith('/icon.ico')) return image();
      return new Response(
        new ReadableStream({
          start(controller) {
            controller.enqueue(new TextEncoder().encode(html));
          },
          cancel() {
            cancelled = true;
          },
        }),
        { headers: { 'content-type': 'text/html', 'content-length': String(html.length) } },
      );
    });
    expect(await cache.read('https://example.com')).toEqual({
      url: 'https://example.com/icon.ico',
      dataUrl: 'data:image/x-icon;base64,AAABAA==',
    });
    expect(calls).toContain('https://example.com/icon.ico');
    expect(cancelled).toBe(true);
  });

  test('parses a prefix at the byte limit without requiring the entire HTML response', async () => {
    const { cache } = fixture((url) =>
      url.endsWith('/favicon.ico')
        ? missing()
        : url.endsWith('/icon.ico')
          ? image()
          : new Response(`<link rel="icon" href="/icon.ico">` + 'x'.repeat(300_000), {
              headers: { 'content-type': 'text/html' },
            }),
    );
    expect(await cache.read('https://example.com')).not.toBeNull();
  });

  test('resolves icon addresses against the first base href and the redirected page', async () => {
    const { cache, calls } = fixture((url) => {
      if (url.endsWith('/favicon.ico')) return missing();
      if (url === 'https://example.com/')
        return new Response('', { status: 302, headers: { location: '/app/home' } });
      if (url.endsWith('/app/home'))
        return new Response(
          `<base target="_blank"><base href="./assets/"><base href="https://ignored.example/"><link rel="icon" href="icon.ico">`,
          { headers: { 'content-type': 'text/html' } },
        );
      return url === 'https://example.com/app/assets/icon.ico' ? image() : missing();
    });
    expect(await cache.read('https://example.com')).not.toBeNull();
    expect(calls.at(-1)).toBe('https://example.com/app/assets/icon.ico');
  });

  test('continues discovery after Renderer rejects conventional and declared icons', async () => {
    const { cache, calls } = fixture((url) => {
      if (url === 'https://example.com/')
        return new Response(
          `<link rel="icon" href="/favicon.ico"><link rel="icon" href="/first.ico"><link rel="icon" href="/second.ico">`,
          { headers: { 'content-type': 'text/html' } },
        );
      return image();
    });
    await cache.read('https://example.com');
    const rejected = ['https://example.com/favicon.ico'];
    expect(await cache.read('https://example.com', rejected)).toEqual({
      url: 'https://example.com/first.ico',
      dataUrl: 'data:image/x-icon;base64,AAABAA==',
    });
    rejected.push('https://example.com/first.ico');
    expect(await cache.read('https://example.com', rejected)).toEqual({
      url: 'https://example.com/second.ico',
      dataUrl: 'data:image/x-icon;base64,AAABAA==',
    });
    expect(calls.filter((url) => url.endsWith('/favicon.ico'))).toHaveLength(1);
    expect(calls.filter((url) => url.endsWith('/first.ico'))).toHaveLength(1);
  });

  test.each([
    '<script>const template = "</head>";</script>',
    '<!-- </head> -->',
    '<style>body::before { content: "</head>"; }</style>',
    '<title>literal </head> text</title>',
    '<template><body></body></template>',
  ])('keeps reading past closing-head text in inert markup: %s', async (inert) => {
    let cancelled = false;
    let reads = 0;
    const chunks = [`<head>${inert}`, '<link rel="icon" href="/real.ico"></head>'];
    const { cache, calls } = fixture((url) => {
      if (url.endsWith('/favicon.ico')) return missing();
      if (url.endsWith('/real.ico')) return image();
      return new Response(
        new ReadableStream({
          pull(controller) {
            const chunk = chunks[reads++];
            if (chunk) controller.enqueue(new TextEncoder().encode(chunk));
            // Keep the body open so discovery must stop at the actual closing head.
          },
          cancel() {
            cancelled = true;
          },
        }),
        { headers: { 'content-type': 'text/html' } },
      );
    });
    expect(await cache.read('https://example.com')).toEqual({
      url: 'https://example.com/real.ico',
      dataUrl: 'data:image/x-icon;base64,AAABAA==',
    });
    expect(calls.at(-1)).toBe('https://example.com/real.ico');
    expect(cancelled).toBe(true);
  });

  const headClosures = [
    ['<head><link rel="icon" href="/real.ico">', '</head>'],
    ['<link rel="icon" href="/real.ico">', '</head>'],
    ['<head><link rel="icon" href="/real.ico">', '<body>'],
    ['<link rel="icon" href="/real.ico">', '<body>'],
    ['<head><link rel="icon" href="/real.ico">', '<main>'],
    ['<link rel="icon" href="/real.ico">', '<main>'],
    ['<head><link rel="icon" href="/real.ico">', '<frameset>'],
    ['<link rel="icon" href="/real.ico">', '<frameset>'],
  ];
  test.each(
    headClosures.flatMap(([head, closing]) =>
      [false, true].map((byteChunks) => [head!, closing!, byteChunks] as const),
    ),
  )(
    'stops after head closes before a stalled body: %s %s (byte chunks: %s)',
    async (head, closing, byteChunks) => {
      let cancelled = false;
      const { cache, calls } = fixture((url) => {
        if (url.endsWith('/favicon.ico')) return missing();
        if (url.endsWith('/real.ico')) return image();
        const encoder = new TextEncoder();
        const chunks = byteChunks
          ? [...encoder.encode(head + closing)].map((byte) => new Uint8Array([byte]))
          : [encoder.encode(head), encoder.encode(closing)];
        return new Response(
          new ReadableStream({
            pull(controller) {
              const chunk = chunks.shift();
              if (chunk) controller.enqueue(chunk);
              // The body stays open without producing more bytes.
            },
            cancel() {
              cancelled = true;
            },
          }),
          { headers: { 'content-type': 'text/html' } },
        );
      });
      expect(await cache.read('https://example.com')).toEqual({
        url: 'https://example.com/real.ico',
        dataUrl: 'data:image/x-icon;base64,AAABAA==',
      });
      expect(cancelled).toBe(true);
      expect(calls).toEqual([
        'https://example.com/favicon.ico',
        'https://example.com/',
        'https://example.com/real.ico',
      ]);
    },
  );

  test('ignores base and icon tags in comments, scripts and templates', async () => {
    const fake = '<base href="/old/"><link rel="icon" href="old.ico">';
    const { cache, calls } = fixture((url) => {
      if (url.endsWith('/favicon.ico')) return missing();
      if (url === 'https://example.com/')
        return new Response(
          `<head><!-- ${fake} --><script>const template = '${fake}';</script><template>${fake}</template><base href="/assets/"><link rel="icon" href="real.ico"></head>`,
          { headers: { 'content-type': 'text/html' } },
        );
      return image();
    });
    expect(await cache.read('https://example.com')).toEqual({
      url: 'https://example.com/assets/real.ico',
      dataUrl: 'data:image/x-icon;base64,AAABAA==',
    });
    expect(calls).toEqual([
      'https://example.com/favicon.ico',
      'https://example.com/',
      'https://example.com/assets/real.ico',
    ]);
  });

  test.each(['&#38;', '&#x26;', '&amp;', '&AMP;'])(
    'decodes HTML character references in icon addresses: %s',
    async (entity) => {
      const { cache, calls } = fixture((url) => {
        if (url.endsWith('/favicon.ico')) return missing();
        if (url === 'https://example.com/')
          return new Response(
            `<head><base href="/ass&#101;ts/"><link rel="ic&#111;n" href="real.ico?a=1${entity}b=2"></head>`,
            { headers: { 'content-type': 'text/html' } },
          );
        return url === 'https://example.com/assets/real.ico?a=1&b=2' ? image() : missing();
      });
      expect(await cache.read('https://example.com')).not.toBeNull();
      expect(calls.at(-1)).toBe('https://example.com/assets/real.ico?a=1&b=2');
    },
  );

  test('preserves UTF-8 characters and HTML tokens split across chunks', async () => {
    const html = new TextEncoder().encode('<head><link rel="icon" href="/图标.ico"></head>');
    const { cache, calls } = fixture((url) => {
      if (url.endsWith('/favicon.ico')) return missing();
      if (url === 'https://example.com/')
        return new Response(
          new ReadableStream({
            start(controller) {
              for (const byte of html) controller.enqueue(new Uint8Array([byte]));
              controller.close();
            },
          }),
          { headers: { 'content-type': 'text/html' } },
        );
      return url === 'https://example.com/%E5%9B%BE%E6%A0%87.ico' ? image() : missing();
    });
    expect(await cache.read('https://example.com')).not.toBeNull();
    expect(calls.at(-1)).toBe('https://example.com/%E5%9B%BE%E6%A0%87.ico');
  });

  test('returns pending promptly and keeps the same queued lookup alive', async () => {
    let finish!: (response: Response) => void;
    let reads = 0;
    const cache = new WebsiteFaviconCache(
      (() => {
        reads++;
        return new Promise<Response>((resolve) => {
          finish = resolve;
        });
      }) as unknown as typeof fetch,
      5,
    );
    expect(await cache.read('https://example.com')).toEqual({ status: 'pending' });
    expect(await cache.read('https://example.com')).toEqual({ status: 'pending' });
    finish(image());
    expect(await cache.read('https://example.com')).toEqual({
      url: 'https://example.com/favicon.ico',
      dataUrl: 'data:image/x-icon;base64,AAABAA==',
    });
    expect(reads).toBe(1);
  });
});
