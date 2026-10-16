import { parsePatch } from 'diff';
import { FileRelativePathSchema, type GitExportPatchResult } from '@hearth/contracts';
import { decodeGitPatchPath } from './turn-diff-evidence.ts';

/** Git path headers use C escapes over UTF-8 bytes rather than JSON Unicode escapes. */
export function quoteGitPatchPath(path: string): string {
  let quoted = '"';
  for (const byte of Buffer.from(path, 'utf8')) {
    if (byte === 34 || byte === 92) quoted += '\\' + String.fromCharCode(byte);
    else if (byte < 32 || byte >= 127) quoted += '\\' + byte.toString(8).padStart(3, '0');
    else quoted += String.fromCharCode(byte);
  }
  return quoted + '"';
}

/** Only complete, path-safe provider patches can be exported; display-only fragments cannot. */
export function exportHistoricalPatch(patch: string): GitExportPatchResult {
  if (Buffer.byteLength(patch) > 6_000_000) return { state: 'unavailable', reason: 'tooLarge' };
  if (!patch.trim()) return { state: 'unavailable', reason: 'empty' };
  try {
    const files = parsePatch(patch);
    const paths = new Set<string>();
    if (!files.length || /^(?:GIT binary patch|Binary files|Submodule )/m.test(patch))
      throw new Error('Incomplete patch');
    for (const file of files) {
      if (!file.hunks.length) throw new Error('No complete content evidence');
      for (const name of [file.oldFileName, file.newFileName]) {
        if (name === '/dev/null') continue;
        if (!name || !/^[ab]\//.test(name)) throw new Error('Missing patch path');
        FileRelativePathSchema.parse(decodeGitPatchPath(name).slice(2));
      }
      const path = file.newFileName === '/dev/null' ? file.oldFileName! : file.newFileName!;
      if (paths.has(path)) throw new Error('Duplicate file');
      paths.add(path);
    }
    return { state: 'ready', patch };
  } catch {
    return { state: 'unavailable', reason: 'historical' };
  }
}
