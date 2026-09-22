import { describe, expect, test } from 'bun:test';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { AgentCode } from '@hearth/ui/components/agents/agent-code';

import {
  CODE_FONT_SIZE_STORAGE_KEY,
  DEFAULT_CODE_FONT_SIZE,
  DEFAULT_UI_FONT_SIZE,
  UI_FONT_SIZE_STORAGE_KEY,
  applyTypography,
  clampFontSize,
  readStoredCodeFontSize,
  readStoredUiFontSize,
  writeStoredFontSize,
} from '../src/renderer/theme/typography-state';

function memoryStorage(initial: Record<string, string> = {}) {
  const values = new Map(Object.entries(initial));
  return {
    getItem: (key: string) => values.get(key) ?? null,
    setItem: (key: string, value: string) => {
      values.set(key, value);
    },
    values,
  };
}

describe('Renderer typography preferences', () => {
  test('applies the code typography token to shared Agent code surfaces', () => {
    const markup = renderToStaticMarkup(
      createElement(AgentCode, { code: 'const value = 1;', language: 'typescript' }),
    );
    expect(markup).toContain('code-font-size');
    expect(markup).not.toContain('text-xs');
  });

  test('accepts only persisted integers inside each supported range', () => {
    expect(readStoredUiFontSize(memoryStorage({ [UI_FONT_SIZE_STORAGE_KEY]: '11' }))).toBe(11);
    expect(readStoredUiFontSize(memoryStorage({ [UI_FONT_SIZE_STORAGE_KEY]: '16' }))).toBe(16);
    expect(readStoredUiFontSize(memoryStorage({ [UI_FONT_SIZE_STORAGE_KEY]: '10' }))).toBe(
      DEFAULT_UI_FONT_SIZE,
    );
    expect(readStoredUiFontSize(memoryStorage({ [UI_FONT_SIZE_STORAGE_KEY]: '12.5' }))).toBe(
      DEFAULT_UI_FONT_SIZE,
    );

    expect(readStoredCodeFontSize(memoryStorage({ [CODE_FONT_SIZE_STORAGE_KEY]: '8' }))).toBe(8);
    expect(readStoredCodeFontSize(memoryStorage({ [CODE_FONT_SIZE_STORAGE_KEY]: '24' }))).toBe(24);
    expect(readStoredCodeFontSize(memoryStorage({ [CODE_FONT_SIZE_STORAGE_KEY]: '25' }))).toBe(
      DEFAULT_CODE_FONT_SIZE,
    );
    expect(readStoredCodeFontSize(memoryStorage({ [CODE_FONT_SIZE_STORAGE_KEY]: 'invalid' }))).toBe(
      DEFAULT_CODE_FONT_SIZE,
    );
  });

  test('rounds and constrains interactive values to the requested range', () => {
    expect(clampFontSize(10, 11, 16)).toBe(11);
    expect(clampFontSize(13.6, 11, 16)).toBe(14);
    expect(clampFontSize(25, 8, 24)).toBe(24);
  });

  test('applies CSS tokens and persists validated values', () => {
    const properties = new Map<string, string>();
    const root = {
      style: {
        setProperty: (name: string, value: string) => {
          properties.set(name, value);
        },
      },
    } as unknown as HTMLElement;
    const storage = memoryStorage();

    applyTypography(15, 18, root);
    writeStoredFontSize(UI_FONT_SIZE_STORAGE_KEY, 15, storage);
    writeStoredFontSize(CODE_FONT_SIZE_STORAGE_KEY, 18, storage);

    expect(properties).toEqual(
      new Map([
        ['--ui-font-size', '15px'],
        ['--code-font-size', '18px'],
      ]),
    );
    expect(storage.values.get(UI_FONT_SIZE_STORAGE_KEY)).toBe('15');
    expect(storage.values.get(CODE_FONT_SIZE_STORAGE_KEY)).toBe('18');
  });
});
