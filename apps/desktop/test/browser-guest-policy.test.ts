import { describe, expect, test } from 'bun:test';

import {
  isAllowedBrowserGuestUrl,
  isAllowedBrowserPartition,
} from '../src/main/browser-guest-policy';

describe('Browser guest policy', () => {
  test('accepts product-owned durable and private partitions only', () => {
    expect(isAllowedBrowserPartition('persist:hearth-browser-default')).toBeTrue();
    expect(isAllowedBrowserPartition('persist:hearth-browser-workspace-workspace_1')).toBeTrue();
    expect(isAllowedBrowserPartition('hearth-browser-private-tab-1')).toBeTrue();
    expect(isAllowedBrowserPartition('persist:untrusted')).toBeFalse();
  });

  test('accepts web URLs and rejects privileged or executable schemes', () => {
    expect(isAllowedBrowserGuestUrl('about:blank')).toBeTrue();
    expect(isAllowedBrowserGuestUrl('https://example.com/')).toBeTrue();
    expect(isAllowedBrowserGuestUrl('http://localhost:3000/')).toBeTrue();
    expect(isAllowedBrowserGuestUrl('file:///etc/passwd')).toBeFalse();
    expect(isAllowedBrowserGuestUrl('javascript:alert(1)')).toBeFalse();
  });
});
