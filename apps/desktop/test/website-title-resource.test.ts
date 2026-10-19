import { expect, test } from 'bun:test';
import {
  WebsiteTitleResources,
  websiteTitleUrl,
  bareWebsiteTitleUrl,
} from '../src/renderer/components/website-title-resource';

test('shares pending titles and immutable snapshots across consumers and remounts', async () => {
  let resolve!: (result: { title: string }) => void;
  const response = new Promise<{ title: string }>((done) => {
    resolve = done;
  });
  let reads = 0,
    notifications = 0;
  const resources = new WebsiteTitleResources(async () => {
    reads++;
    return response;
  });
  const url = 'https://example.com/page';
  const unsubscribe = resources.subscribe(url, () => notifications++);
  const loading = resources.load(url);
  expect(resources.snapshot(url).loading).toBe(true);
  expect(resources.load(url)).toBe(loading);
  await Promise.resolve();
  expect(reads).toBe(1);
  resolve({ title: 'Trip Detail v2' });
  await loading;
  const snapshot = resources.snapshot(url);
  expect(snapshot).toEqual({ title: 'Trip Detail v2', loading: false });
  unsubscribe();
  const remount = resources.subscribe(url, () => {});
  await resources.load(url);
  expect(resources.snapshot(url)).toBe(snapshot);
  expect(reads).toBe(1);
  expect(notifications).toBe(2);
  remount();
});

test('keeps loading across pending IPC replies and stops shimmer on failure', async () => {
  let reads = 0;
  const resources = new WebsiteTitleResources(
    async () => {
      reads++;
      return reads < 3 ? { status: 'pending' } : null;
    },
    async () => {},
  );
  await resources.load('https://example.com/failure');
  expect(resources.snapshot('https://example.com/failure')).toEqual({
    title: undefined,
    loading: false,
  });
  await resources.load('https://example.com/failure');
  expect(reads).toBe(3);
  const failed = new WebsiteTitleResources(async () => {
    throw new Error('Unavailable bridge');
  });
  await failed.load('https://example.com/failure');
  expect(failed.snapshot('https://example.com/failure').loading).toBe(false);
});

test('normalizes page identity while preserving query parameters and excluding unsafe schemes', () => {
  expect(websiteTitleUrl('https://example.com/p?file=one#section')).toBe(
    'https://example.com/p?file=one',
  );
  expect(websiteTitleUrl('https://example.com/p?file=two')).toBe('https://example.com/p?file=two');
  for (const href of [
    'file:///tmp/x',
    'javascript:alert(1)',
    'https://user:pass@example.com',
    'not a url',
  ])
    expect(websiteTitleUrl(href)).toBeUndefined();
});

test('replaces bare URL labels, including GFM www links, while preserving descriptive labels', () => {
  expect(
    bareWebsiteTitleUrl('https://example.com/p?file=one', 'https://example.com/p?file=one'),
  ).toBe('https://example.com/p?file=one');
  expect(bareWebsiteTitleUrl('http://www.example.com/p', 'www.example.com/p')).toBe(
    'http://www.example.com/p',
  );
  expect(bareWebsiteTitleUrl('https://example.com/p', 'View prototype')).toBeUndefined();
  expect(
    bareWebsiteTitleUrl('https://example.com/p?file=one', 'https://example.com/p?file=two'),
  ).toBeUndefined();
  expect(bareWebsiteTitleUrl('file:///tmp/a', 'file:///tmp/a')).toBeUndefined();
});
