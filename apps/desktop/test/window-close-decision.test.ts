import { describe, expect, it } from 'bun:test';

import {
  matchesPendingCloseRequest,
  resolveWindowCloseAction,
} from '../src/main/window-close-decision';

describe('window close decision', () => {
  it('allows a Renderer-approved close', () => {
    expect(
      resolveWindowCloseAction({
        approved: true,
        rendererReady: true,
        rendererProcessGone: false,
        rendererCrashed: false,
      }),
    ).toBe('allow-approved');
  });

  it('allows close when the Renderer is not ready or unavailable', () => {
    expect(
      resolveWindowCloseAction({
        approved: false,
        rendererReady: false,
        rendererProcessGone: false,
        rendererCrashed: false,
      }),
    ).toBe('allow-unavailable');
    expect(
      resolveWindowCloseAction({
        approved: false,
        rendererReady: true,
        rendererProcessGone: true,
        rendererCrashed: false,
      }),
    ).toBe('allow-unavailable');
    expect(
      resolveWindowCloseAction({
        approved: false,
        rendererReady: true,
        rendererProcessGone: false,
        rendererCrashed: true,
      }),
    ).toBe('allow-unavailable');
  });

  it('requires confirmation from a live Renderer', () => {
    expect(
      resolveWindowCloseAction({
        approved: false,
        rendererReady: true,
        rendererProcessGone: false,
        rendererCrashed: false,
      }),
    ).toBe('request-confirmation');
  });

  it('rejects stale and malformed close responses', () => {
    expect(matchesPendingCloseRequest({ requestId: 2 }, 2)).toBeTrue();
    expect(matchesPendingCloseRequest({ requestId: 2 }, 1)).toBeFalse();
    expect(matchesPendingCloseRequest({ requestId: 2 }, '2')).toBeFalse();
    expect(matchesPendingCloseRequest(undefined, 2)).toBeFalse();
  });
});
