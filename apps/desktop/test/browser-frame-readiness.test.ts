import { describe, expect, test } from 'bun:test';
import { waitForBrowserFrame } from '../src/main/browser-frame-readiness';

describe('Browser restored frame readiness', () => {
  test('waits past old-size pixels until the physical viewport matches', async () => {
    let captures = 0;
    const guest = {
      isDestroyed: () => false,
      capturePage: async () => ({
        getSize: () =>
          ++captures === 1 ? { width: 800, height: 496 } : { width: 1040, height: 1040 },
      }),
    } as unknown as Parameters<typeof waitForBrowserFrame>[0];
    expect(await waitForBrowserFrame(guest, { width: 1040, height: 1040 }, () => true)).toBe(true);
    expect(captures).toBe(2);
  });

  test('returns cancellation for a superseded request even when the old frame matches', async () => {
    let current = true;
    const guest = {
      isDestroyed: () => false,
      capturePage: async () => {
        current = false;
        return { getSize: () => ({ width: 1040, height: 1040 }) };
      },
    } as unknown as Parameters<typeof waitForBrowserFrame>[0];
    expect(await waitForBrowserFrame(guest, { width: 1040, height: 1040 }, () => current)).toBe(
      false,
    );
  });

  test('treats destruction during capture as cancellation', async () => {
    let destroyed = false;
    const guest = {
      isDestroyed: () => destroyed,
      capturePage: async () => {
        destroyed = true;
        throw new Error('Object has been destroyed');
      },
    } as unknown as Parameters<typeof waitForBrowserFrame>[0];
    expect(await waitForBrowserFrame(guest, { width: 1040, height: 1040 }, () => true)).toBe(false);
  });

  test('preserves capture failures for a live current guest', async () => {
    const guest = {
      isDestroyed: () => false,
      capturePage: async () => {
        throw new Error('Capture failed');
      },
    } as unknown as Parameters<typeof waitForBrowserFrame>[0];
    await expect(
      waitForBrowserFrame(guest, { width: 1040, height: 1040 }, () => true),
    ).rejects.toThrow('Capture failed');
  });
});
