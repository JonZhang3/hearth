import type {
  GitFileStatus,
  GitHistoryAuthor,
  GitHistoryItem,
  WorkspaceId,
} from '@hearth/contracts';
import type { HistoryDatePreset } from './source-control-history-filter';

export interface SourceControlViewState {
  changesScrollTop: number;
  collapsedHistoryPaths: ReadonlySet<string>;
  debouncedHistoryQuery: string;
  expandedHistoryCommits: ReadonlySet<string>;
  filterKey: string;
  history: readonly GitHistoryItem[];
  historyAuthors: readonly GitHistoryAuthor[];
  historyCursor: string | null | undefined;
  historyCustomAfter: string;
  historyCustomBefore: string;
  historyDatePreset: HistoryDatePreset;
  historyError?: string;
  historyFiles: Readonly<
    Record<string, Array<{ path: string; previousPath?: string; status: GitFileStatus }>>
  >;
  historyQuery: string;
  historyRevision: number;
  historyScrollTop: number;
  scopeKey: string;
  selectedAuthorEmails: readonly string[];
  worktreeHistoryExpanded: boolean;
}

const states = new Map<WorkspaceId, SourceControlViewState>();

export function readSourceControlViewState(
  workspaceId: WorkspaceId,
): SourceControlViewState | undefined {
  return states.get(workspaceId);
}

export function writeSourceControlViewState(
  workspaceId: WorkspaceId,
  state: SourceControlViewState,
): void {
  states.delete(workspaceId);
  states.set(workspaceId, state);
  while (states.size > 12) states.delete(states.keys().next().value!);
}

export function clearSourceControlViewState(workspaceId: WorkspaceId): void {
  states.delete(workspaceId);
}
