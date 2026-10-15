import { expect, test } from 'bun:test';
import { parseDiffFromFile } from '@pierre/diffs';
import {
  defaultDiffDisplay,
  resolveDiffDisplay,
  readDiffDisplayState,
  saveDiffDisplayState,
  deleteDiffDisplayState,
  diffApplyCommand,
} from '../src/renderer/features/files/diff-toolbar-state';
import { whitespaceDiffOptions } from '../src/renderer/features/files/diff-parse-options';

test('follows Settings until a tab overrides layout and forgets closed tabs', () => {
  expect(resolveDiffDisplay(defaultDiffDisplay, 'inline').layout).toBe('unified');
  expect(resolveDiffDisplay(defaultDiffDisplay, 'side-by-side').layout).toBe('split');
  saveDiffDisplayState('tab', { ...defaultDiffDisplay, layout: 'unified' });
  expect(resolveDiffDisplay(readDiffDisplayState('tab'), 'side-by-side').layout).toBe('unified');
  deleteDiffDisplayState('tab');
  expect(resolveDiffDisplay(readDiffDisplayState('tab'), 'side-by-side').layout).toBe('split');
});

test('ignores horizontal whitespace while retaining source and real changes', () => {
  const before = { name: 'a.ts', contents: '  a = 1;\n\tb = 2;\n' };
  const after = { name: 'a.ts', contents: '\ta= 1;\n b = 3;\n' };
  const result = parseDiffFromFile(before, after, whitespaceDiffOptions, true);
  expect(result.hunks.reduce((n, h) => n + h.additionLines, 0)).toBe(1);
  expect(result.additionLines.join('')).toBe(after.contents);
  expect(result.deletionLines.join('')).toBe(before.contents);
  const whitespaceOnly = parseDiffFromFile(
    before,
    { ...before, contents: 'a=1;\nb=2;\n' },
    whitespaceDiffOptions,
    true,
  );
  expect(whitespaceOnly.hunks.length).toBe(0);
});

test('quotes shell input and chooses a delimiter absent from patch lines', () => {
  const patch = 'HEARTH_PATCH\nHEARTH_PATCH_\n$(printf literal)\n';
  expect(diffApplyCommand(patch)).toBe("git apply <<'HEARTH_PATCH__'\n" + patch + 'HEARTH_PATCH__');
});
