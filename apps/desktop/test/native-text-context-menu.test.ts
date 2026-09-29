import { describe, expect, test } from 'bun:test';
import type { ContextMenuParams, MenuItemConstructorOptions } from 'electron';

import {
  createGoogleSearchUrl,
  createNativeTextContextMenuTemplate,
} from '../src/main/native-text-context-menu-policy';

const editFlags: ContextMenuParams['editFlags'] = {
  canUndo: false,
  canRedo: true,
  canCut: false,
  canCopy: true,
  canPaste: true,
  canDelete: false,
  canSelectAll: true,
  canEditRichly: false,
};

const actions = {
  lookUpSelection: () => undefined,
  searchSelection: () => undefined,
};

function itemKey(item: MenuItemConstructorOptions): string {
  if (item.type === 'separator') return 'separator';
  return item.role ?? item.label ?? '';
}

describe('native text context menu', () => {
  test('does not open outside editable or selected text contexts', () => {
    expect(
      createNativeTextContextMenuTemplate(
        { editFlags, isEditable: false, selectionText: '' },
        'darwin',
        actions,
      ),
    ).toEqual([]);
  });

  test('provides the full editing menu and applies edit availability', () => {
    const template = createNativeTextContextMenuTemplate(
      { editFlags, isEditable: true, selectionText: '' },
      'darwin',
      actions,
    );

    expect(template.map(itemKey)).toEqual([
      'undo',
      'redo',
      'separator',
      'cut',
      'copy',
      'paste',
      'separator',
      'selectAll',
    ]);
    expect(template.find((item) => item.role === 'undo')?.enabled).toBe(false);
    expect(template.find((item) => item.role === 'redo')?.enabled).toBe(true);
    expect(template.find((item) => item.role === 'cut')?.enabled).toBe(false);
    expect(template.find((item) => item.role === 'paste')?.enabled).toBe(true);
  });

  test('adds macOS lookup and web search for selected read-only text', () => {
    const template = createNativeTextContextMenuTemplate(
      {
        editFlags,
        isEditable: false,
        selectionText: '  A long\nselection that should be shortened for display  ',
      },
      'darwin',
      actions,
    );

    expect(template.map(itemKey)).toEqual([
      'Look Up “A long selection that sh…”',
      'Search with Google',
      'separator',
      'copy',
    ]);
  });

  test('omits lookup outside macOS while retaining search and copy', () => {
    const template = createNativeTextContextMenuTemplate(
      { editFlags, isEditable: false, selectionText: 'selected text' },
      'win32',
      actions,
    );

    expect(template.map(itemKey)).toEqual(['Search with Google', 'separator', 'copy']);
  });

  test('encodes the complete trimmed selection into an HTTPS Google URL', () => {
    const url = new URL(createGoogleSearchUrl('  a&b 中文  '));

    expect(url.protocol).toBe('https:');
    expect(url.origin).toBe('https://www.google.com');
    expect(url.pathname).toBe('/search');
    expect(url.searchParams.get('q')).toBe('a&b 中文');
  });
});
