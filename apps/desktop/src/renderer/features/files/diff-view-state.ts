import type { editor } from 'monaco-editor';

const DIFF_VIEW_STATE_LIMIT = 20;
const diffViewStates = new Map<string, editor.IDiffEditorViewState>();

export function readDiffViewState(tabId: string): editor.IDiffEditorViewState | undefined {
  return diffViewStates.get(tabId);
}

export function writeDiffViewState(tabId: string, state: editor.IDiffEditorViewState | null): void {
  if (!state) return;
  diffViewStates.delete(tabId);
  diffViewStates.set(tabId, state);
  while (diffViewStates.size > DIFF_VIEW_STATE_LIMIT)
    diffViewStates.delete(diffViewStates.keys().next().value!);
}

export function clearDiffViewState(tabId: string): void {
  diffViewStates.delete(tabId);
}
