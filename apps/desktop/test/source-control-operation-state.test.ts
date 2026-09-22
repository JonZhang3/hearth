import { describe, expect, test } from 'bun:test';
import type { WorkspaceId } from '@hearth/contracts';

import {
  getSourceControlOperationBusy,
  runSourceControlOperation,
} from '../src/renderer/features/source-control/source-control-operation-state';

const workspaceId = 'workspace-source-control-operation' as WorkspaceId;

describe('Source Control operation state', () => {
  test('allows only one mutation per Workspace', async () => {
    let release!: () => void;
    const first = runSourceControlOperation(
      workspaceId,
      () =>
        new Promise<void>((resolve) => {
          release = resolve;
        }),
    );

    expect(getSourceControlOperationBusy(workspaceId)).toBeTrue();
    expect(await runSourceControlOperation(workspaceId, async () => undefined)).toBeFalse();
    release();
    expect(await first).toBeTrue();
    expect(getSourceControlOperationBusy(workspaceId)).toBeFalse();
  });
});
