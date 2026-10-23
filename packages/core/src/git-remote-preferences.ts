import type { GitRefChange, WorkspaceSession } from '@hearth/contracts';

type Preferences = WorkspaceSession['sidebar']['sourceControl'];

/** Preserves comparison/history selections through remote renames and clears removed refs. */
export function remapGitRemotePreferences(
  preferences: Preferences,
  changes: readonly GitRefChange[],
): Preferences {
  const aliases = new Map(changes.map(({ from, to }) => [from, to]));
  const mapRef = (ref: string): string | null => (aliases.has(ref) ? aliases.get(ref)! : ref);
  const targetBranch = preferences.targetBranch ? mapRef(preferences.targetBranch) : null;
  const refs =
    preferences.historyRefFilter.mode === 'custom'
      ? preferences.historyRefFilter.refs.map(mapRef).filter((ref): ref is string => ref !== null)
      : [];
  const historyRefFilter =
    preferences.historyRefFilter.mode === 'custom'
      ? refs.length
        ? { mode: 'custom' as const, refs }
        : { mode: 'auto' as const }
      : preferences.historyRefFilter;
  return { ...preferences, targetBranch, historyRefFilter };
}
