import { describe, expect, test } from 'bun:test';

import {
  getTreeRowContentInset,
  TREE_DISCLOSURE_COLUMN_WIDTH,
  TREE_LEVEL_INDENT,
  TREE_ROW_INLINE_PADDING,
} from '../src/renderer/components/virtual-tree/tree-layout';

describe('tree layout', () => {
  test('advances each nested level by the shared tree indent', () => {
    expect(getTreeRowContentInset(2, true) - getTreeRowContentInset(1, true)).toBe(
      TREE_LEVEL_INDENT,
    );
  });

  test('aligns leaf content with directory content after its disclosure icon', () => {
    expect(getTreeRowContentInset(1, false)).toBe(
      TREE_LEVEL_INDENT + TREE_ROW_INLINE_PADDING + TREE_DISCLOSURE_COLUMN_WIDTH,
    );
  });

  test('uses one compact level step across all tree surfaces', () => {
    expect(TREE_LEVEL_INDENT).toBe(16);
  });
});
