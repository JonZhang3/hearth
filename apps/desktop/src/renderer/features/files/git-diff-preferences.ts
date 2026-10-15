import type { GitDiffSource } from '@hearth/contracts';

export type DiffLayoutPreference = 'side-by-side' | 'inline';

export type GitDiffSourceSummary =
  | { key: `sourceControl.area.${Extract<GitDiffSource, { kind: 'status' }>['area']}` }
  | { key: 'sourceControl.comparisonAgainst'; values: { target: string } }
  | { key: 'sourceControl.diffToolbar.commitSource'; values: { commit: string } }
  | { key: 'chatResponse.changedFiles' };

export const DEFAULT_DIFF_LAYOUT_STORAGE_KEY = 'hearth-default-diff-layout';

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
