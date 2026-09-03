import { describe, expect, test } from 'bun:test';

import { chatComposerLayout } from '../src/renderer/features/chat/chat-composer-layout';

describe('chat Composer layout', () => {
  test('keeps the full footer when enough width is available', () => {
    expect(chatComposerLayout(780)).toEqual({ compactControls: false, compactModelPicker: false });
  });

  test('moves mode controls into the overflow menu below 620px', () => {
    expect(chatComposerLayout(619)).toEqual({ compactControls: true, compactModelPicker: false });
  });

  test('compacts the model picker below 420px', () => {
    expect(chatComposerLayout(419)).toEqual({ compactControls: true, compactModelPicker: true });
  });
});
