import type { editor, IDisposable, IRange } from 'monaco-editor';

const FIND_CONTROLLER_ID = 'editor.contrib.findController';

export interface MonacoFindSnapshot {
  isRegex: boolean;
  isReplaceRevealed: boolean;
  isRevealed: boolean;
  matchCase: boolean;
  matchesCount: number;
  matchesPosition: number;
  preserveCase: boolean;
  replaceString: string;
  searchInSelection: boolean;
  searchString: string;
  wholeWord: boolean;
}

interface MonacoFindStateUpdate {
  isReplaceRevealed?: boolean;
  replaceString?: string;
  searchString?: string;
}

interface MonacoFindState {
  readonly isRegex: boolean;
  readonly isReplaceRevealed: boolean;
  readonly isRevealed: boolean;
  readonly matchCase: boolean;
  readonly matchesCount: number;
  readonly matchesPosition: number;
  readonly preserveCase: boolean;
  readonly replaceString: string;
  readonly searchScope: IRange[] | null;
  readonly searchString: string;
  readonly wholeWord: boolean;
  change(update: MonacoFindStateUpdate, moveCursor: boolean, updateHistory?: boolean): void;
  onFindReplaceStateChange(listener: () => void): IDisposable;
}

/** Defines the narrow internal Monaco contribution boundary used by the custom Find view. */
export interface MonacoFindController extends editor.IEditorContribution {
  closeFindWidget(): void;
  getState(): MonacoFindState;
  moveToNextMatch(): boolean;
  moveToPrevMatch(): boolean;
  replace(): boolean;
  replaceAll(): boolean;
  selectAllMatches(): boolean;
  toggleCaseSensitive(): void;
  togglePreserveCase(): void;
  toggleRegex(): void;
  toggleSearchScope(): void;
  toggleWholeWords(): void;
}

/** Resolves Monaco's eager Find contribution without exposing its private implementation elsewhere. */
export function getMonacoFindController(
  instance: editor.IStandaloneCodeEditor,
): MonacoFindController | null {
  return instance.getContribution<MonacoFindController>(FIND_CONTROLLER_ID);
}

/** Copies mutable Monaco Find state into a stable React snapshot. */
export function readMonacoFindSnapshot(controller: MonacoFindController): MonacoFindSnapshot {
  const state = controller.getState();
  return {
    isRegex: state.isRegex,
    isReplaceRevealed: state.isReplaceRevealed,
    isRevealed: state.isRevealed,
    matchCase: state.matchCase,
    matchesCount: state.matchesCount,
    matchesPosition: state.matchesPosition,
    preserveCase: state.preserveCase,
    replaceString: state.replaceString,
    searchInSelection: state.searchScope !== null,
    searchString: state.searchString,
    wholeWord: state.wholeWord,
  };
}

/** Matches Monaco's native regular-expression validation before submitting the query. */
export function isValidMonacoFindRegex(value: string): boolean {
  if (!value) return true;
  try {
    new RegExp(value, 'gu');
    return true;
  } catch {
    return false;
  }
}
