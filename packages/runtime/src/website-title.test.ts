import { describe, expect, test } from 'bun:test';
import { WebsiteTitleInputSchema } from '@hearth/contracts';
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
});
