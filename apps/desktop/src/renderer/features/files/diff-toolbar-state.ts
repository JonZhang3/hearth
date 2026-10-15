import type { DiffDisplayOptions } from './diff-controls';
import type { DiffLayoutPreference } from './git-diff-preferences';

export type DiffDisplayState = Omit<DiffDisplayOptions, 'layout'> & {
  layout?: DiffDisplayOptions['layout'];
};
const states = new Map<string, DiffDisplayState>();
export const defaultDiffDisplay: DiffDisplayState = {
  wrap: true,
  fullFile: false,
  wordDiff: true,
  ignoreWhitespace: false,
};
export function readDiffDisplayState(id: string): DiffDisplayState {
  return states.get(id) ?? { ...defaultDiffDisplay };
}
export function saveDiffDisplayState(id: string, state: DiffDisplayState): void {
  states.set(id, state);
}
export function deleteDiffDisplayState(id: string): void {
  states.delete(id);
}
/** A tab follows Settings until the user explicitly chooses a local layout. */
export function resolveDiffDisplay(
  state: DiffDisplayState,
  fallback: DiffLayoutPreference,
): DiffDisplayOptions {
  return { ...state, layout: state.layout ?? (fallback === 'side-by-side' ? 'split' : 'unified') };
}

/** Shell input stays literal, including substitutions and a patch containing heredoc-like lines. */
export function diffApplyCommand(patch: string): string {
  let delimiter = 'HEARTH_PATCH';
  while (patch.split('\n').includes(delimiter)) delimiter += '_';
  return `git apply <<'${delimiter}'\n${patch}${patch.endsWith('\n') ? '' : '\n'}${delimiter}`;
}
