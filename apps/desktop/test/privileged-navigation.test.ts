import { describe, expect, mock, test } from 'bun:test';

import {
  installPrivilegedNavigationPolicy,
  normalizeExternalUrl,
} from '../src/main/privileged-navigation';

interface NavigationEvent {
  preventDefault(): void;
}

function installPolicy(developmentRendererUrl?: string) {
  let openHandler: ((details: { url: string }) => { action: string }) | undefined;
  let navigateHandler: ((event: NavigationEvent, url: string) => void) | undefined;
  const openExternal = mock(async (_url: string) => undefined);
  const contents = {
    setWindowOpenHandler: (handler: typeof openHandler) => {
      openHandler = handler;
    },
    on: (event: string, handler: typeof navigateHandler) => {
      if (event === 'will-navigate') navigateHandler = handler;
      return contents;
    },
  };
  installPrivilegedNavigationPolicy(contents as never, openExternal, developmentRendererUrl);
  return { openExternal, openHandler: openHandler!, navigateHandler: navigateHandler! };
}

describe('privileged application window navigation', () => {
  test('normalizes only HTTP and HTTPS external URLs', () => {
    expect(normalizeExternalUrl('https://example.com/docs')).toBe('https://example.com/docs');
    expect(normalizeExternalUrl('http://localhost:3000')).toBe('http://localhost:3000/');
    expect(normalizeExternalUrl('file:///etc/passwd')).toBeUndefined();
    expect(normalizeExternalUrl('javascript:alert(1)')).toBeUndefined();
  });

  test('denies new windows and routes safe URLs to the system browser', async () => {
    const policy = installPolicy();
    expect(policy.openHandler({ url: 'https://example.com' })).toEqual({ action: 'deny' });
    expect(policy.openHandler({ url: 'file:///etc/passwd' })).toEqual({ action: 'deny' });
    await Promise.resolve();
    expect(policy.openExternal).toHaveBeenCalledTimes(1);
    expect(policy.openExternal).toHaveBeenCalledWith('https://example.com/');
  });

  test('blocks external navigation but permits the development Renderer origin', async () => {
    const policy = installPolicy('http://localhost:5173');
    const externalEvent = { preventDefault: mock(() => undefined) };
    policy.navigateHandler(externalEvent, 'https://example.com/docs');
    expect(externalEvent.preventDefault).toHaveBeenCalledTimes(1);

    const rendererEvent = { preventDefault: mock(() => undefined) };
    policy.navigateHandler(rendererEvent, 'http://localhost:5173/settings');
    expect(rendererEvent.preventDefault).not.toHaveBeenCalled();
    await Promise.resolve();
    expect(policy.openExternal).toHaveBeenCalledWith('https://example.com/docs');
  });
});
