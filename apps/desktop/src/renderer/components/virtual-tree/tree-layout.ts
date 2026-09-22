/** Defines the shared horizontal level step for File Explorer and Source Control trees. */
export const TREE_LEVEL_INDENT = 16;

/** Matches the leading padding inside a File Explorer tree row. */
export const TREE_ROW_INLINE_PADDING = 8;

/** Reserves the disclosure-icon column so leaf and directory labels align. */
export const TREE_DISCLOSURE_COLUMN_WIDTH = 20;

/** Returns the content inset for a tree row at the requested level. */
export function getTreeRowContentInset(level: number, hasDisclosure: boolean): number {
  return (
    level * TREE_LEVEL_INDENT +
    TREE_ROW_INLINE_PADDING +
    (hasDisclosure ? 0 : TREE_DISCLOSURE_COLUMN_WIDTH)
  );
}
