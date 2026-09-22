import { describe, expect, test } from 'bun:test';

import {
  exceedsSelectionDragThreshold,
  hasSelectedText,
  SELECTION_CLICK_DRAG_THRESHOLD,
} from '../src/renderer/features/files/monaco-interactions';

describe('Monaco editor interactions', () => {
  test('keeps movement at the drag threshold as a click', () => {
    const origin = { clientX: 10, clientY: 20 };

    expect(
      exceedsSelectionDragThreshold(origin, {
        clientX: 10 + SELECTION_CLICK_DRAG_THRESHOLD,
        clientY: 20,
      }),
    ).toBeFalse();
  });

  test('recognizes movement beyond the threshold as a drag', () => {
    expect(
      exceedsSelectionDragThreshold({ clientX: 10, clientY: 20 }, { clientX: 15, clientY: 20 }),
    ).toBeTrue();
  });

  test('distinguishes selected text from Monaco whole-line clipboard behavior', () => {
    expect(hasSelectedText(null)).toBeFalse();
    expect(hasSelectedText([{ isEmpty: () => true }])).toBeFalse();
    expect(hasSelectedText([{ isEmpty: () => true }, { isEmpty: () => false }])).toBeTrue();
  });
});
