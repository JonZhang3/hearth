import { describe, expect, test } from 'bun:test';
import { createSystemFontCatalog, normalizeSystemFontFamilies } from '../src/main/system-fonts';

describe('System font catalog', () => {
  test('returns one sorted family per name without style variants or control characters', () => {
    expect(
      normalizeSystemFontFamilies([' Menlo ', '', 'Arial', 'menlo', 'bad\nname', '苹方']),
    ).toEqual(['Arial', 'Menlo', '苹方'].sort((a, b) => a.localeCompare(b)));
  });

  test('shares pending work and discovers newly installed fonts on the next request', async () => {
    let resolve!: (fonts: string[]) => void;
    let calls = 0;
    const catalog = createSystemFontCatalog(() => {
      calls += 1;
      return new Promise<string[]>((done) => {
        resolve = done;
      });
    });
    const first = catalog();
    expect(catalog()).toBe(first);
    expect(calls).toBe(1);
    resolve(['Menlo']);
    expect(await first).toEqual(['Menlo']);
    const refreshed = catalog();
    expect(calls).toBe(2);
    resolve(['Arial', 'Menlo']);
    expect(await refreshed).toEqual(['Arial', 'Menlo']);
  });

  test('allows retry after an enumeration failure', async () => {
    let calls = 0;
    const catalog = createSystemFontCatalog(async () => {
      if (++calls === 1) throw new Error('unavailable');
      return ['Arial'];
    });
    await expect(catalog()).rejects.toThrow('unavailable');
    expect(await catalog()).toEqual(['Arial']);
  });
});
