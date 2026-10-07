import type { WebsiteFaviconResult } from '@hearth/contracts';
import { expect, test } from 'bun:test';
import { WebsiteFaviconResources } from '../src/renderer/components/website-favicon-resource';

const favicon = (dataUrl: string, url = 'https://example.com/favicon.ico') => ({ url, dataUrl });

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((next) => {
    resolve = next;
  });
  return { promise, resolve };
}

test('coalesces consumers and publishes only decoded favicons', async () => {
  let reads = 0;
  let notifications = 0;
  const decoded = deferred<void>();
  const decoding = deferred<void>();
  const resources = new WebsiteFaviconResources(
    async () => {
      reads++;
      return favicon('icon');
    },
    async () => {
      decoding.resolve();
      await decoded.promise;
    },
  );
  const unsubscribe = resources.subscribe('https://example.com', () => notifications++);
  const first = resources.load('https://example.com');
  expect(resources.load('https://example.com')).toBe(first);
  await decoding.promise;
  expect(resources.snapshot('https://example.com')).toBeUndefined();
  expect(notifications).toBe(0);
  decoded.resolve();
  await first;
  expect(resources.snapshot('https://example.com')).toBe('icon');
  expect(notifications).toBe(1);
  unsubscribe();
  expect(resources.snapshot('https://example.com')).toBe('icon');
  await resources.load('https://example.com');
  expect(reads).toBe(1);
});

test('retains negative and decode-failure results across remounts', async () => {
  for (const src of [null, 'invalid-image']) {
    let reads = 0;
    const resources = new WebsiteFaviconResources(
      async (_origin, rejectedUrls) => {
        reads++;
        return src && !rejectedUrls?.length ? favicon(src) : null;
      },
      async () => {
        throw new Error('Invalid image');
      },
    );
    await resources.load('https://example.com');
    await resources.load('https://example.com');
    expect(resources.snapshot('https://example.com')).toBeUndefined();
    expect(reads).toBe(src ? 2 : 1);
  }
});

test('shares image failures without invalidating another website or retrying immediately', async () => {
  let reads = 0;
  let notifications = 0;
  const resources = new WebsiteFaviconResources(
    async (origin) => {
      reads++;
      return favicon(origin, `${origin}/favicon.ico`);
    },
    async () => {},
  );
  await resources.load('https://first.example');
  await resources.load('https://second.example');
  resources.subscribe('https://first.example', () => notifications++);
  resources.fail('https://first.example', 'old-image');
  expect(notifications).toBe(0);
  resources.fail('https://first.example', 'https://first.example');
  expect(notifications).toBe(1);
  expect(resources.snapshot('https://first.example')).toBeUndefined();
  expect(resources.snapshot('https://second.example')).toBe('https://second.example');
  await resources.load('https://first.example');
  expect(reads).toBe(2);
});

test('late asynchronous lookups remain scoped to their original website', async () => {
  const first = deferred<WebsiteFaviconResult>();
  const resources = new WebsiteFaviconResources(
    (origin) =>
      origin === 'https://first.example'
        ? first.promise
        : Promise.resolve(favicon('second', 'https://second.example/favicon.ico')),
    async () => {},
  );
  const pending = resources.load('https://first.example');
  await resources.load('https://second.example');
  expect(resources.snapshot('https://second.example')).toBe('second');
  first.resolve(favicon('first', 'https://first.example/favicon.ico'));
  await pending;
  expect(resources.snapshot('https://first.example')).toBe('first');
  expect(resources.snapshot('https://second.example')).toBe('second');
});

test('bounds unused entries while retaining icons with mounted consumers', async () => {
  const resources = new WebsiteFaviconResources(
    async (origin) => favicon(origin, `${origin}/favicon.ico`),
    async () => {},
  );
  const unsubscribe = resources.subscribe('https://pinned.example', () => {});
  await resources.load('https://pinned.example');
  for (let index = 0; index < 260; index++) await resources.load(`https://site${index}.example`);
  expect(resources.snapshot('https://site0.example')).toBeUndefined();
  expect(resources.snapshot('https://pinned.example')).toBe('https://pinned.example');
  expect(resources.snapshot('https://site259.example')).toBe('https://site259.example');
  unsubscribe();
});

test('waits for queued work without publishing or caching a failure', async () => {
  let reads = 0;
  let notifications = 0;
  const resources = new WebsiteFaviconResources(
    async () => (++reads < 4 ? { status: 'pending' } : favicon('icon')),
    async () => {},
    async () => {
      expect(resources.snapshot('https://example.com')).toBeUndefined();
      expect(notifications).toBe(0);
    },
  );
  resources.subscribe('https://example.com', () => notifications++);
  await resources.load('https://example.com');
  expect(resources.snapshot('https://example.com')).toBe('icon');
  expect(reads).toBe(4);
  expect(notifications).toBe(1);
});

test('rejects undecodable candidates and publishes the first decodable alternative', async () => {
  const requests: string[][] = [];
  const decoded: string[] = [];
  const resources = new WebsiteFaviconResources(
    async (_origin, rejected = []) => {
      requests.push([...rejected]);
      return rejected.length === 0
        ? favicon('broken')
        : favicon('valid', 'https://example.com/assets/icon.svg');
    },
    async (src) => {
      decoded.push(src);
      if (src === 'broken') throw new Error('Undecodable');
    },
  );
  await resources.load('https://example.com');
  expect(requests).toEqual([[], ['https://example.com/favicon.ico']]);
  expect(decoded).toEqual(['broken', 'valid']);
  expect(resources.snapshot('https://example.com')).toBe('valid');
});
