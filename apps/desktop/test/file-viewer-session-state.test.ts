import { describe, expect, test } from 'bun:test';

import {
  clearFileViewerSessionState,
  readNotebookViewerSessionState,
  writeNotebookViewerSessionState,
} from '../src/renderer/features/files/file-viewer-session-state';

describe('File Viewer session state', () => {
  test('clears Notebook trust with its owning Tab', () => {
    const key = 'workspace-1:tab-1:notebook';
    writeNotebookViewerSessionState(key, { activeCell: 'cell-1', scrollTop: 120, trusted: true });

    clearFileViewerSessionState('workspace-1:tab-1:');

    expect(readNotebookViewerSessionState(key)).toBeUndefined();
  });
});
