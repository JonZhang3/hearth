import { expect, test } from 'bun:test';
import { loadDiffFile } from '../src/renderer/features/files/diff-load-queue';

test('bounds requests and skips canceled queued files without leaking a slot', async () => {
  let active = 0,
    peak = 0,
    invoked = 0;
  const releases: Array<() => void> = [];
  const controllers = Array.from({ length: 8 }, () => new AbortController());
  const promises = controllers.map((controller) =>
    loadDiffFile(async () => {
      invoked++;
      active++;
      peak = Math.max(peak, active);
      await new Promise<void>((resolve) => releases.push(resolve));
      active--;
      return 'done';
    }, controller.signal),
  );
  await Promise.resolve();
  expect(active).toBe(4);
  controllers[7]!.abort();
  while (invoked < 7 || active) {
    releases.splice(0).forEach((release) => release());
    await Promise.resolve();
    await Promise.resolve();
    await Promise.resolve();
  }
  const values = await Promise.all(promises);
  expect(peak).toBe(4);
  expect(invoked).toBe(7);
  expect(values[7]).toBeUndefined();
});
