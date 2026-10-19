import { describe, expect, test } from 'bun:test';
import { WebsiteTitleInputSchema, WebsiteTitleResultSchema } from '@hearth/contracts';
import {
  isAllowedWebsiteResolution,
  isPublicWebsiteAddress,
  WebsiteTitleCache,
} from './website-title';

const html = (head: string) =>
  new Response(`<html><head>${head}</head><body>ignored</body></html>`, {
    headers: { 'content-type': 'text/html; charset=utf-8' },
  });

describe('website page titles', () => {
  test('prefers decoded Open Graph titles and ignores inert markup', async () => {
    const cache = new WebsiteTitleCache(async () =>
      html(`
      <title>Fallback</title>
      <!-- <meta property="og:title" content="Comment"> -->
      <script>const text = '<meta property="og:title" content="Script">';</script>
      <template><meta property="og:title" content="Template"></template>
      <meta property="og:title" content="Trip &amp; Details &#x202e; v2">
    `),
    );
    const result = await cache.read('https://example.com/trip');
    expect(result).toEqual({ title: 'Trip & Details v2' });
    expect(WebsiteTitleResultSchema.parse(result)).toEqual(result);
  });

  test('decodes HTTP and HTML charset declarations, BOMs and split encoded bytes', async () => {
    const cases = [
      {
        bytes: Buffer.from('<head><title>Caf\xe9</title></head>', 'latin1'),
        contentType: 'text/html; charset="iso-8859-1"',
        title: 'Café',
      },
      {
        bytes: Buffer.from(
          '<head><meta charset="windows-1252"><title>Caf\xe9</title></head>',
          'latin1',
        ),
        contentType: 'text/html',
        title: 'Café',
      },
      {
        bytes: Buffer.concat([
          Buffer.from(
            '<head><meta http-equiv="content-type" content="text/html; charset=gbk"><title>',
          ),
          Buffer.from([0xd6, 0xd0, 0xce, 0xc4]),
          Buffer.from('</title></head>'),
        ]),
        contentType: 'text/html',
        title: '中文',
      },
      {
        bytes: Buffer.from('<head><meta charset="utf-8"><title>Caf\xe9</title></head>', 'latin1'),
        contentType: 'text/html; charset=windows-1252',
        title: 'Café',
      },
      {
        bytes: Buffer.from('\ufeff<head><title>中文</title></head>', 'utf16le'),
        contentType: 'text/html; charset=utf-8',
        title: '中文',
      },
      {
        bytes: Buffer.from('<head><title>中文</title></head>'),
        contentType: 'text/html',
        title: '中文',
      },
    ];
    for (const entry of cases) {
      const cache = new WebsiteTitleCache(
        async () =>
          new Response(
            new ReadableStream({
              start(controller) {
                for (const byte of entry.bytes) controller.enqueue(Uint8Array.of(byte));
                controller.close();
              },
            }),
            { headers: { 'content-type': entry.contentType } },
          ),
      );
      expect(await cache.read('https://example.com/encoding')).toEqual({ title: entry.title });
    }
  });

  test('retains the URL for invalid encoded bytes and caches the failure', async () => {
    let calls = 0;
    const cache = new WebsiteTitleCache(async () => {
      calls++;
      return new Response(Buffer.from('<head><title>Caf\xe9</title></head>', 'latin1'), {
        headers: { 'content-type': 'text/html; charset=utf-8' },
      });
    });
    expect(await cache.read('https://example.com/bad-encoding')).toBeNull();
    expect(await cache.read('https://example.com/bad-encoding')).toBeNull();
    expect(calls).toBe(1);
  });

  test('contains invalid native HTTP statuses without crashing the Runtime process', async () => {
    // Exercise Node's real HTTP parser and Response constructor in an isolated process.
    const build = await Bun.build({
      entrypoints: [import.meta.dir + '/website-title.ts'],
      target: 'node',
      format: 'cjs',
    });
    expect(build.success).toBe(true);
    const child = Bun.spawn(
      [
        'node',
        '-e',
        `
      const assert = require('node:assert/strict');
      const net = require('node:net');
      const http = require('node:http');
      const dns = require('node:dns/promises');
      const Module = require('node:module');
      const originalRequest = http.request;
      let requests = 0;
      const server = net.createServer(socket => socket.once('data', () => {
        requests++;
        const status = requests === 1 ? '999 Custom' : '200 OK';
        const body = '<head><title>Recovered</title></head>';
        socket.end('HTTP/1.1 ' + status + '\\r\\nContent-Type: text/html\\r\\nContent-Length: ' +
          Buffer.byteLength(body) + '\\r\\nConnection: close\\r\\n\\r\\n' + body);
      }));
      server.listen(0, '127.0.0.1', async () => {
        try {
          dns.lookup = async () => [{ address: '1.1.1.1', family: 4 }];
          // Keep address validation intact; route only the test connection to the local server.
          http.request = (options, callback) => originalRequest({ ...options,
            hostname: '127.0.0.1', port: server.address().port }, callback);
          const compiled = new Module('website-title-regression');
          compiled._compile(require('node:fs').readFileSync(0, 'utf8'), 'website-title-regression.cjs');
          const cache = new compiled.exports.WebsiteTitleCache(undefined, 1000, 500);
          assert.equal(await cache.read('http://example.com/invalid'), null);
          assert.equal(await cache.read('http://example.com/invalid'), null);
          assert.deepEqual(await cache.read('http://example.com/valid'), { title: 'Recovered' });
          assert.equal(requests, 2);
        } catch (error) {
          console.error(error);
          process.exitCode = 1;
        } finally {
          server.close();
        }
      });
    `,
      ],
      {
        stdin: new Blob([await build.outputs[0]!.text()]),
        stdout: 'pipe',
        stderr: 'pipe',
      },
    );
    const stderr = await new Response(child.stderr).text();
    expect({ exitCode: await child.exited, stderr }).toEqual({ exitCode: 0, stderr: '' });
  });

  test('retains page queries and coalesces fragment variants', async () => {
    const calls: string[] = [];
    const cache = new WebsiteTitleCache(async (url) => {
      calls.push(url.href);
      return html(`<title>${url.searchParams.get('file')}</title>`);
    });
    const [first, repeated, second] = await Promise.all([
      cache.read('https://example.com/design?file=one#top'),
      cache.read('https://example.com/design?file=one#bottom'),
      cache.read('https://example.com/design?file=two'),
    ]);
    expect(first).toEqual({ title: 'one' });
    expect(repeated).toEqual(first);
    expect(second).toEqual({ title: 'two' });
    expect(calls).toEqual([
      'https://example.com/design?file=one',
      'https://example.com/design?file=two',
    ]);
    await cache.read('https://example.com/design?file=one');
    expect(calls).toHaveLength(2);
  });

  test('follows bounded redirects and rejects credentials and private redirects', async () => {
    const calls: string[] = [];
    const cache = new WebsiteTitleCache(async (url) => {
      calls.push(url.href);
      if (url.pathname === '/ok')
        return new Response(null, { status: 302, headers: { location: '/page?q=1' } });
      if (url.pathname === '/private')
        return new Response(null, { status: 302, headers: { location: 'http://127.0.0.1/admin' } });
      if (url.pathname === '/credentials')
        return new Response(null, {
          status: 302,
          headers: { location: 'https://user:pass@example.com/' },
        });
      if (url.pathname === '/loop')
        return new Response(null, { status: 302, headers: { location: '/loop' } });
      return html('<title>Page</title>');
    });
    expect(await cache.read('https://example.com/ok')).toEqual({ title: 'Page' });
    expect(calls).toContain('https://example.com/page?q=1');
    expect(await cache.read('https://example.com/private')).toBeNull();
    expect(await cache.read('https://example.com/credentials')).toBeNull();
    expect(await cache.read('https://example.com/loop')).toBeNull();
    expect(calls.filter((url) => url.endsWith('/loop'))).toHaveLength(4);
    expect(calls.every((url) => url.startsWith('https://example.com/'))).toBe(true);
  });

  test('rejects non-web inputs, credentials and non-public addresses before requesting', async () => {
    let calls = 0;
    const cache = new WebsiteTitleCache(async () => {
      calls++;
      return html('<title>Wrong</title>');
    });
    for (const url of [
      'file:///tmp/x',
      'javascript:alert(1)',
      'https://user:pass@example.com',
      'http://localhost',
      'http://localhost.',
      'http://198.18.0.88',
      'http://foo.localhost',
      'http://printer.local',
      'http://127.1',
      'http://10.1.2.3',
      'http://[::1]',
      'http://[::ffff:127.0.0.1]',
    ])
      expect(await cache.read(url)).toBeNull();
    expect(calls).toBe(0);
    for (const ip of [
      '0.0.0.0',
      '127.0.0.1',
      '10.0.0.1',
      '100.64.1.1',
      '169.254.169.254',
      '172.16.1.1',
      '192.168.1.1',
      '224.0.0.1',
      '::1',
      '::ffff:127.0.0.1',
      'fc00::1',
      'fe80::1',
      '2001:db8::1',
      '2002:7f00:1::',
    ])
      expect(isPublicWebsiteAddress(ip)).toBe(false);
    expect(isAllowedWebsiteResolution('example.com', '198.18.0.88')).toBe(true);
    expect(isAllowedWebsiteResolution('198.18.0.88', '198.18.0.88')).toBe(false);
    expect(isAllowedWebsiteResolution('example.com', '127.0.0.1')).toBe(false);
    expect(isAllowedWebsiteResolution('example.com', '::1')).toBe(false);
    expect(isPublicWebsiteAddress('1.1.1.1')).toBe(true);
    expect(isPublicWebsiteAddress('2606:4700:4700::1111')).toBe(true);
    expect(
      WebsiteTitleInputSchema.safeParse({ url: 'https://user:pass@example.com' }).success,
    ).toBe(false);
  });

  test('falls back for login/error pages, missing titles, non-HTML and failed requests, caching failures', async () => {
    const responses = [
      () => html('<title>Log in - Example</title>'),
      () => html('<title>Just a moment...</title>'),
      () => html('<title> </title>'),
      () => html(`<title>${'x'.repeat(301)}</title>`),
      () =>
        new Response('<title>Not a page</title>', { headers: { 'content-type': 'text/plain' } }),
      () =>
        new Response('<title>Not found</title>', {
          status: 404,
          headers: { 'content-type': 'text/html' },
        }),
      () => {
        throw new Error('offline');
      },
    ];
    for (const response of responses) {
      let calls = 0;
      const cache = new WebsiteTitleCache(async () => {
        calls++;
        return response();
      });
      expect(await cache.read('https://example.com/failure')).toBeNull();
      expect(await cache.read('https://example.com/failure')).toBeNull();
      expect(calls).toBe(1);
    }
  });

  test('stops after the head and bounds body reads', async () => {
    for (const head of [
      Buffer.from('<head><title>Fast</title></head>'),
      Buffer.from('\ufeff<head><title>Fast</title></head>', 'utf16le'),
    ]) {
      let canceled = false;
      const cache = new WebsiteTitleCache(
        async () =>
          new Response(
            new ReadableStream({
              start(controller) {
                controller.enqueue(head);
              },
              cancel() {
                canceled = true;
              },
            }),
            { headers: { 'content-type': 'text/html' } },
          ),
      );
      expect(await cache.read('https://example.com/stream')).toEqual({ title: 'Fast' });
      expect(canceled).toBe(true);
    }
    const bounded = new WebsiteTitleCache(async () =>
      html(' '.repeat(256 * 1024) + '<title>Too late</title>'),
    );
    expect(await bounded.read('https://example.com/large')).toBeNull();
  });

  test('retains complete titles when a body character is split at the stopped read boundary', async () => {
    for (const entry of [
      { charset: 'utf-8', encoding: 'utf8' as const, character: Buffer.from('中') },
      { charset: 'utf-8', encoding: 'utf8' as const, character: Buffer.from('😀') },
      {
        charset: 'utf-16le',
        encoding: 'utf16le' as const,
        character: Buffer.from('😀', 'utf16le'),
      },
      { charset: 'gbk', encoding: 'ascii' as const, character: Buffer.from([0xd6, 0xd0]) },
    ]) {
      const head = Buffer.from('<head><title>Valid title</title></head><body>', entry.encoding);
      for (let split = 1; split < entry.character.length; split++) {
        let canceled = false;
        let calls = 0;
        const cache = new WebsiteTitleCache(async () => {
          calls++;
          return new Response(
            new ReadableStream({
              start(controller) {
                controller.enqueue(Buffer.concat([head, entry.character.subarray(0, split)]));
                // The unread body remains pending, as it can on a streaming website.
              },
              cancel() {
                canceled = true;
              },
            }),
            { headers: { 'content-type': `text/html; charset=${entry.charset}` } },
          );
        });
        expect(await cache.read('https://example.com/split-body')).toEqual({
          title: 'Valid title',
        });
        expect(canceled).toBe(true);
        expect(await cache.read('https://example.com/split-body')).toEqual({
          title: 'Valid title',
        });
        expect(calls).toBe(1);
      }
    }
  });

  test('times out a stalled lookup and caches its failure', async () => {
    let calls = 0;
    let aborted = false;
    const cache = new WebsiteTitleCache(
      async (_url, signal) => {
        calls++;
        return new Promise<Response>((_resolve, reject) => {
          signal.addEventListener(
            'abort',
            () => {
              aborted = true;
              reject(new Error('aborted'));
            },
            { once: true },
          );
        });
      },
      100,
      10,
    );
    expect(await cache.read('https://example.com/slow')).toBeNull();
    expect(await cache.read('https://example.com/slow')).toBeNull();
    expect(aborted).toBe(true);
    expect(calls).toBe(1);
  });

  test('queues lookups with pending replies and limits concurrent requests', async () => {
    let active = 0,
      maximum = 0,
      calls = 0;
    const cache = new WebsiteTitleCache(async () => {
      calls++;
      active++;
      maximum = Math.max(maximum, active);
      await new Promise((resolve) => setTimeout(resolve, 10));
      active--;
      return html('<title>Queued</title>');
    }, 1);
    const urls = Array.from({ length: 12 }, (_, index) => `https://example.com/${index}`);
    expect(
      (await Promise.all(urls.map((url) => cache.read(url)))).every(
        (result) => result && 'status' in result,
      ),
    ).toBe(true);
    const results = await Promise.all(
      urls.map(async (url) => {
        let result;
        do {
          result = await cache.read(url);
        } while (result && 'status' in result);
        return result;
      }),
    );
    expect(results.every((result) => result && 'title' in result)).toBe(true);
    expect(maximum).toBe(4);
    expect(calls).toBe(12);
  });
});
