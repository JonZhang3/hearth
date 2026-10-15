import { deleteDiffDisplayState } from './diff-toolbar-state';
import type { GitDiffSource } from '@hearth/contracts';
import type { editor } from 'monaco-editor';

export type DiffLayoutPreference = 'side-by-side' | 'inline';

export interface GitDiffToolbarState {
  layout: DiffLayoutPreference;
  wordWrap: boolean;
}

export type GitDiffSourceSummary =
  | { key: `sourceControl.area.${Extract<GitDiffSource, { kind: 'status' }>['area']}` }
  | { key: 'sourceControl.comparisonAgainst'; values: { target: string } }
  | { key: 'sourceControl.diffToolbar.commitSource'; values: { commit: string } }
  | { key: 'chatResponse.changedFiles' };

export const DEFAULT_DIFF_LAYOUT_STORAGE_KEY = 'hearth-default-diff-layout';

const MAX_TRANSIENT_DIFF_STATES = 20;
const transientDiffStates = new Map<string, GitDiffToolbarState>();

/** Reads a validated default layout without making Renderer storage mandatory. */
export function readStoredDefaultDiffLayout(
  storage?: Pick<Storage, 'getItem'>,
): DiffLayoutPreference {
  try {
    const value =
      storage?.getItem(DEFAULT_DIFF_LAYOUT_STORAGE_KEY) ??
      (typeof window === 'undefined'
        ? null
        : window.localStorage.getItem(DEFAULT_DIFF_LAYOUT_STORAGE_KEY));
    if (value === 'side-by-side' || value === 'inline') return value;
  } catch {
    // Side-by-side remains the stable default when persistence is unavailable.
  }
  return 'side-by-side';
}

/** Persists the default layout while retaining the live in-memory preference on failure. */
export function writeStoredDefaultDiffLayout(
  layout: DiffLayoutPreference,
  storage?: Pick<Storage, 'setItem'>,
): void {
  try {
    (storage ?? window.localStorage).setItem(DEFAULT_DIFF_LAYOUT_STORAGE_KEY, layout);
  } catch {
    // The current Renderer session still reflects the selected layout.
  }
}

/** Restores one tab-local toolbar state and bounds stale entries from closed tabs. */
export function readGitDiffToolbarState(
  tabId: string,
  defaultLayout: DiffLayoutPreference,
): GitDiffToolbarState {
  const existing = transientDiffStates.get(tabId);
  if (existing) {
    transientDiffStates.delete(tabId);
    transientDiffStates.set(tabId, existing);
    return existing;
  }
  const state = { layout: defaultLayout, wordWrap: false } satisfies GitDiffToolbarState;
  transientDiffStates.set(tabId, state);
  while (transientDiffStates.size > MAX_TRANSIENT_DIFF_STATES) {
    transientDiffStates.delete(transientDiffStates.keys().next().value!);
  }
  return state;
}

/** Saves a temporary toolbar override for the lifetime of the Renderer process. */
export function writeGitDiffToolbarState(tabId: string, state: GitDiffToolbarState): void {
  transientDiffStates.delete(tabId);
  transientDiffStates.set(tabId, state);
}

/** Removes the temporary view state when its owning tab closes. */
export function deleteGitDiffToolbarState(tabId: string): void {
  transientDiffStates.delete(tabId);
  deleteDiffDisplayState(tabId);
}

/** Maps toolbar state to options that update an existing Monaco DiffEditor in place. */
export function gitDiffEditorViewOptions(
  state: GitDiffToolbarState,
): Pick<
  editor.IDiffEditorOptions,
  'diffWordWrap' | 'renderSideBySide' | 'useInlineViewWhenSpaceIsLimited'
> {
  return {
    diffWordWrap: state.wordWrap ? 'on' : 'off',
    renderSideBySide: state.layout === 'side-by-side',
    useInlineViewWhenSpaceIsLimited: false,
  };
}

/** Describes the localized source label without coupling the pure rule to i18n. */
export function gitDiffSourceSummary(source: GitDiffSource): GitDiffSourceSummary {
  if (source.kind === 'status') return { key: `sourceControl.area.${source.area}` };
  if (source.kind === 'committed') {
    return { key: 'sourceControl.comparisonAgainst', values: { target: source.target } };
  }
  if (source.kind === 'chat-activity') return { key: 'chatResponse.changedFiles' };
  return {
    key: 'sourceControl.diffToolbar.commitSource',
    values: { commit: source.commit.slice(0, 7) },
  };
}
