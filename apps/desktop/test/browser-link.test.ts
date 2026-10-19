import { expect, test } from 'bun:test';
import {
  browserWebsiteUrl,
  opensInSystemBrowser,
} from '../src/renderer/features/browser/browser-link';

test('uses Cmd-click on macOS and Ctrl-click on Windows and Linux', () => {
  for (const platform of ['darwin', 'win32', 'linux']) {
    expect(opensInSystemBrowser({ metaKey: false, ctrlKey: false }, platform)).toBe(false);
    expect(opensInSystemBrowser({ metaKey: true, ctrlKey: false }, platform)).toBe(
      platform === 'darwin',
    );
    expect(opensInSystemBrowser({ metaKey: false, ctrlKey: true }, platform)).toBe(
      platform !== 'darwin',
    );
    expect(opensInSystemBrowser({ metaKey: true, ctrlKey: true }, platform)).toBe(true);
  }
});

test('keeps the original website URL and rejects addresses unsupported by app Browser tabs', () => {
  const url = 'https://example.com/design?file=Trip+Detail+v2&via=share#add-stop';
  expect(browserWebsiteUrl(url)).toBe(url);
  expect(browserWebsiteUrl('http://localhost:5173/')).toBe('http://localhost:5173/');
  for (const value of [
    undefined,
    '',
    'not a URL',
    'javascript:alert(1)',
    'file:///tmp/a',
    'mailto:hi@example.com',
    'https://user:pass@example.com',
  ])
    expect(browserWebsiteUrl(value)).toBeUndefined();
});
