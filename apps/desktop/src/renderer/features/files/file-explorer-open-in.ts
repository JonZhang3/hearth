import type {
  AvailableExternalApplication,
  DirectoryEntry,
  ExternalApplicationId,
} from '@hearth/contracts';

import { resolveDefaultExternalApplication } from '../external-applications/external-application-preference';

export interface FileExplorerOpenInState {
  applications: readonly AvailableExternalApplication[];
  defaultApplication: AvailableExternalApplication;
  relativePath: string;
}

/** Resolves visible Open in actions for file entries and the Workspace root only. */
export function resolveFileExplorerOpenInState(
  entry: Pick<DirectoryEntry, 'kind' | 'relativePath'> | undefined,
  applications: readonly AvailableExternalApplication[],
  preferredApplicationId: ExternalApplicationId | null,
  unavailable: boolean,
): FileExplorerOpenInState | undefined {
  if (entry && entry.kind !== 'file') return undefined;
  if (unavailable || applications.length === 0) return undefined;
  const defaultApplicationId = resolveDefaultExternalApplication(
    preferredApplicationId,
    applications,
  );
  const defaultApplication = applications.find(({ id }) => id === defaultApplicationId);
  if (!defaultApplication) return undefined;
  return {
    applications,
    defaultApplication,
    relativePath: entry?.relativePath ?? '',
  };
}
