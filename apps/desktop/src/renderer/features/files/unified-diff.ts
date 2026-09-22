export interface UnifiedDiffLine {
  kind: 'context' | 'addition' | 'deletion' | 'meta';
  content: string;
  oldLine?: number;
  newLine?: number;
}

/** Preserves hunk boundaries and source line numbers from a unified patch. */
export function parseUnifiedDiffLines(diff: string): UnifiedDiffLine[] {
  let oldLine: number | undefined;
  let newLine: number | undefined;
  return diff.split('\n').map((content) => {
    const hunk = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/.exec(content);
    if (hunk) {
      oldLine = Number(hunk[1]);
      newLine = Number(hunk[2]);
      return { kind: 'meta', content };
    }
    if (
      content.startsWith('---') ||
      content.startsWith('+++') ||
      content.startsWith('\\ No newline at end of file') ||
      oldLine === undefined ||
      newLine === undefined
    )
      return { kind: 'meta', content };
    if (content.startsWith('+')) return { kind: 'addition', content, newLine: newLine++ };
    if (content.startsWith('-')) return { kind: 'deletion', content, oldLine: oldLine++ };
    const line = { kind: 'context' as const, content, oldLine, newLine };
    oldLine += 1;
    newLine += 1;
    return line;
  });
}
