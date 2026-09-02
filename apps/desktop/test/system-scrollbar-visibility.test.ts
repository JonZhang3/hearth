import { describe, expect, test } from 'bun:test';

import { resolveSystemScrollbarVisibility } from '../src/main/system-scrollbar-visibility';

describe('System scrollbar visibility', () => {
  test('maps only the explicit macOS Always value to a persistent scrollbar', () => {
    expect(resolveSystemScrollbarVisibility('darwin', 'Always')).toBe('always');
    expect(resolveSystemScrollbarVisibility('darwin', 'WhenScrolling')).toBe('transient');
    expect(resolveSystemScrollbarVisibility('darwin', 'Automatic')).toBe('transient');
    expect(resolveSystemScrollbarVisibility('darwin', 'unknown')).toBe('transient');
    expect(resolveSystemScrollbarVisibility('darwin', undefined)).toBe('transient');
  });

  test('uses transient scrollbars on platforms without an equivalent Electron preference', () => {
    expect(resolveSystemScrollbarVisibility('win32', 'Always')).toBe('transient');
    expect(resolveSystemScrollbarVisibility('linux', 'Always')).toBe('transient');
  });
});
