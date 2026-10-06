import { describe, expect, test } from 'bun:test';
import { createSdkLoader } from './sdk-loader';

describe('Provider SDK loading', () => {
  test('defers import until use and shares concurrent and subsequent requests', async () => {
    let imports = 0;
    let resolve!: (module: { value: number }) => void;
    const load = createSdkLoader(() => {
      imports++;
      return new Promise<{ value: number }>((done) => {
        resolve = done;
      });
    });
    expect(imports).toBe(0);
    const first = load();
    const second = load();
    expect(second).toBe(first);
    await Promise.resolve();
    expect(imports).toBe(1);
    resolve({ value: 42 });
    expect(await first).toEqual({ value: 42 });
    expect(load()).toBe(first);
    expect(imports).toBe(1);
  });

  test('shares a load failure and retries on the next request', async () => {
    let imports = 0;
    const load = createSdkLoader(async () => {
      if (++imports === 1) throw new Error('load failed');
      return { ready: true };
    });
    const first = load();
    expect(load()).toBe(first);
    await expect(first).rejects.toThrow('load failed');
    expect(await load()).toEqual({ ready: true });
    expect(imports).toBe(2);
  });
});
