import { expect, test } from 'bun:test';
import { mkdtemp, mkdir, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { WorkspaceSchema } from '@hearth/contracts';
import { classifyTerminalLinkTarget, resolveTerminalLinkTarget } from './terminal-link-target';

test('classifies existing Workspace files and external directories', async () => {
  const root = await mkdtemp(join(tmpdir(), 'hearth-terminal-link-'));
  const workspacePath = join(root, 'workspace');
  const externalPath = join(root, 'external');
  await mkdir(join(workspacePath, 'src'), { recursive: true });
  await mkdir(join(workspacePath, '..foo'), { recursive: true });
  await mkdir(externalPath);
  await writeFile(join(workspacePath, 'src', 'index.ts'), '');
  await writeFile(join(workspacePath, '..config'), '');
  await writeFile(join(workspacePath, '..foo', 'file.ts'), '');
  const workspace = WorkspaceSchema.parse({
    id: 'workspace-1',
    projectId: 'project-1',
    path: workspacePath,
    branch: 'main',
    head: null,
    isMainWorktree: true,
    availability: 'available',
  });
  try {
    expect(
      await resolveTerminalLinkTarget('./src/index.ts', workspacePath, [workspace]),
    ).toMatchObject({
      status: 'resolved',
      kind: 'file',
      scope: 'workspace',
      workspaceId: workspace.id,
      relativePath: 'src/index.ts',
    });
    expect(
      await resolveTerminalLinkTarget(workspacePath, workspacePath, [workspace]),
    ).toMatchObject({
      status: 'resolved',
      kind: 'workspace',
      scope: 'workspace',
      workspaceId: workspace.id,
    });
    expect(await resolveTerminalLinkTarget('./..config', workspacePath, [workspace])).toMatchObject(
      {
        status: 'resolved',
        kind: 'file',
        scope: 'workspace',
        workspaceId: workspace.id,
        relativePath: '..config',
      },
    );
    expect(
      await resolveTerminalLinkTarget('./..foo/file.ts', workspacePath, [workspace]),
    ).toMatchObject({
      status: 'resolved',
      kind: 'file',
      scope: 'workspace',
      workspaceId: workspace.id,
      relativePath: '..foo/file.ts',
    });
    expect(await resolveTerminalLinkTarget(externalPath, workspacePath, [workspace])).toMatchObject(
      {
        status: 'resolved',
        kind: 'directory',
        scope: 'external',
      },
    );
    expect(await resolveTerminalLinkTarget('./missing.ts', workspacePath, [workspace])).toEqual({
      status: 'unavailable',
    });
    expect(await classifyTerminalLinkTarget('./src/index.ts', workspacePath, [workspace])).toEqual({
      status: 'resolved',
      kind: 'file',
      scope: 'workspace',
      workspaceId: workspace.id,
      relativePath: 'src/index.ts',
    });
    expect(await classifyTerminalLinkTarget(externalPath, workspacePath, [workspace])).toEqual({
      status: 'external-candidate',
      scope: 'external',
    });
    expect(
      await classifyTerminalLinkTarget(join(root, 'missing-external'), workspacePath, [workspace]),
    ).toEqual({
      status: 'external-candidate',
      scope: 'external',
    });
    expect(await classifyTerminalLinkTarget('./missing.ts', workspacePath, [workspace])).toEqual({
      status: 'external-candidate',
      scope: 'external',
    });
  } finally {
    await rm(root, { recursive: true, force: true });
  }
});
