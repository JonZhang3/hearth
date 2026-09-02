import { describe, expect, test } from 'bun:test';
import { WorkspaceIdSchema } from '@hearth/contracts';

import { WorkspaceWatchRegistry } from '../src/main/file-watch-registry';

const workspaceA = WorkspaceIdSchema.parse('workspace-a');
const workspaceB = WorkspaceIdSchema.parse('workspace-b');

describe('File watch registry', () => {
  test('starts on the first retain and stops after the final release', () => {
    const registry = new WorkspaceWatchRegistry();
    expect(registry.retain(1, workspaceA)).toBeTrue();
    expect(registry.retain(1, workspaceA)).toBeFalse();
    expect(registry.retain(2, workspaceA)).toBeFalse();
    expect(registry.release(1, workspaceA)).toBeFalse();
    expect(registry.release(1, workspaceA)).toBeFalse();
    expect(registry.release(2, workspaceA)).toBeTrue();
  });

  test('releases all owner references and retains other active Workspaces', () => {
    const registry = new WorkspaceWatchRegistry();
    registry.retain(1, workspaceA);
    registry.retain(1, workspaceB);
    registry.retain(2, workspaceB);
    expect(registry.releaseOwner(1)).toEqual([workspaceA]);
    expect(registry.activeWorkspaces()).toEqual([workspaceB]);
  });
});
