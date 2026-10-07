import { describe, expect, test } from 'bun:test';

import { createTextMeasurer } from '../src/renderer/theme/use-ui-text-measurement';

describe('UI text measurement', () => {
  test('caches widths within a font and measures again after a family or size change', () => {
    let calls = 0;
    const context = {
      font: '',
      measureText(text: string) {
        calls += 1;
        const scale = this.font.includes('Wide') ? 2 : 1;
        return { width: text.length * parseFloat(this.font) * scale } as TextMetrics;
      },
    };
    const normal = createTextMeasurer('14px Arial', context);
    expect(normal('file.ts')).toBe(98);
    expect(normal('file.ts')).toBe(98);
    expect(calls).toBe(1);
    const wide = createTextMeasurer('14px Wide', context);
    expect(wide('file.ts')).toBe(196);
    const larger = createTextMeasurer('16px Wide', context);
    expect(larger('file.ts')).toBe(224);
    expect(calls).toBe(3);
    // Another mounted list must not change the font used for an uncached label.
    expect(normal('a')).toBe(14);
  });

  test('retains a size-aware estimate when Canvas is unavailable', () => {
    expect(createTextMeasurer('16px Arial', null)('abc')).toBeCloseTo(28.8);
  });
});
