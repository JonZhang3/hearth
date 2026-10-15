import type { FileDiffMetadata } from '@pierre/diffs';

export function nextDiffIndex(current: number, direction: number, count: number): number {
  if (!count) return -1;
  if (current < 0) return direction < 0 ? count - 1 : 0;
  return (current + direction + count) % count;
}

export interface DiffSearchMatch {
  file: FileDiffMetadata;
  line: number;
  side: 'additions' | 'deletions';
}

/** Searches source metadata, including unmounted lines and collapsed context. */
export function findDiffLines(files: FileDiffMetadata[], query: string): DiffSearchMatch[] {
  if (!query) return [];
  const needle = query.toLocaleLowerCase();
  const matches: DiffSearchMatch[] = [];
  for (const file of files) {
    const add = (index: number, line: number, side: DiffSearchMatch['side']) => {
      const text = side === 'additions' ? file.additionLines[index] : file.deletionLines[index];
      if (text?.toLocaleLowerCase().includes(needle)) matches.push({ file, line, side });
    };
    if (!file.isPartial)
      file.additionLines.forEach((_, index) => add(index, index + 1, 'additions'));
    for (const hunk of file.hunks) {
      if (file.isPartial)
        for (let offset = 0; offset < hunk.additionCount; offset++)
          add(hunk.additionLineIndex + offset, hunk.additionStart + offset, 'additions');
      // Context is already searched on the modified side; only include removed lines here.
      for (const block of hunk.hunkContent) {
        if (block.type !== 'change') continue;
        for (let offset = 0; offset < block.deletions; offset++)
          add(
            block.deletionLineIndex + offset,
            hunk.deletionStart + block.deletionLineIndex - hunk.deletionLineIndex + offset,
            'deletions',
          );
      }
    }
  }
  return matches;
}
