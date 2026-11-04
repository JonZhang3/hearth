import { type WorkspaceId } from '@hearth/contracts';
import { afterEach, expect, test } from 'bun:test';
import {
  ApplicationSessionSchema,
  ProjectSchema,
  TerminalLinkResolutionIdSchema,
  WorkspaceSchema,
  type WorkspaceSession,
} from '@hearth/contracts';
import { createWorkspaceSession, insertWorkspaceTab } from '@hearth/core';

import { openTerminalWorkspaceTarget } from '../src/renderer/features/terminal/terminal-workspace-link';
import { useAppStore } from '../src/renderer/store/app-store';

function emptyWorkspaceSession(workspaceId: WorkspaceId): WorkspaceSession {
  return createWorkspaceSession(workspaceId);
}

afterEach(() => {
  useAppStore.setState({
    projects: [],
    application: undefined,
    workspaceSession: undefined,
    fileWorkingCopies: {},
    workspaceError: undefined,
  });
});

test('does not open a Terminal link after a newer Workspace selection wins', async () => {
  const previousWindow = globalThis.window;
  const project = ProjectSchema.parse({
    id: 'project-1',
    name: 'Project',
    rootPath: '/project',
    vcs: 'git',
    createdAt: new Date(0).toISOString(),
    updatedAt: new Date(0).toISOString(),
  });
  const targetWorkspace = WorkspaceSchema.parse({
    id: 'workspace-target',
    projectId: project.id,
    path: '/project/target',
    branch: 'target',
    head: null,
    isMainWorktree: false,
    availability: 'available',
  });
  const competingWorkspace = WorkspaceSchema.parse({
    id: 'workspace-competing',
    projectId: project.id,
    path: '/project/competing',
    branch: 'competing',
    head: null,
    isMainWorktree: false,
    availability: 'available',
  });
  const targetSession = emptyWorkspaceSession(targetWorkspace.id);
  const competingSession = emptyWorkspaceSession(competingWorkspace.id);
  let resolveTargetSession!: (session: WorkspaceSession) => void;
  const pendingTargetSession = new Promise<WorkspaceSession>((resolve) => {
    resolveTargetSession = resolve;
  });
  let targetReadStarted = false;
  const workspaceWrites: WorkspaceSession[] = [];

  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      hearth: {
        getWorkspaceSession: async (workspaceId: WorkspaceId) => {
          if (workspaceId === targetWorkspace.id) {
            targetReadStarted = true;
            return pendingTargetSession;
          }
          return competingSession;
        },
        updateApplicationSession: async (session: unknown) => session,
        updateWorkspaceSession: async (session: WorkspaceSession) => {
          workspaceWrites.push(session);
          return session;
        },
      },
    },
  });
  useAppStore.setState({
    projects: [{ project, workspaces: [targetWorkspace, competingWorkspace] }],
    application: ApplicationSessionSchema.parse({
      schemaVersion: 1,
      currentProjectId: project.id,
      currentWorkspaceId: null,
      currentView: 'workspace',
      standaloneChatStatus: 'placeholder',
      updatedAt: new Date(0).toISOString(),
    }),
    workspaceSession: undefined,
  });

  try {
    const opening = openTerminalWorkspaceTarget({
      status: 'resolved',
      kind: 'file',
      scope: 'workspace',
      resolutionId: TerminalLinkResolutionIdSchema.parse('00000000-0000-4000-8000-000000000001'),
      workspaceId: targetWorkspace.id,
      relativePath: 'src/index.ts',
    });
    while (!targetReadStarted) await Promise.resolve();

    await useAppStore.getState().selectWorkspace(competingWorkspace);
    resolveTargetSession(targetSession);
    await opening;

    expect(useAppStore.getState().workspaceSession).toEqual(competingSession);
    expect(workspaceWrites).toEqual([]);
  } finally {
    if (previousWindow === undefined) delete (globalThis as { window?: Window }).window;
    else Object.defineProperty(globalThis, 'window', { configurable: true, value: previousWindow });
  }
});

test('does not let an older link reopen a file after a newer link in the same Workspace', async () => {
  const previousWindow = globalThis.window;
  const project = ProjectSchema.parse({
    id: 'project-1',
    name: 'Project',
    rootPath: '/project',
    vcs: 'git',
    createdAt: new Date(0).toISOString(),
    updatedAt: new Date(0).toISOString(),
  });
  const workspace = WorkspaceSchema.parse({
    id: 'workspace-target',
    projectId: project.id,
    path: '/project/target',
    branch: 'target',
    head: null,
    isMainWorktree: false,
    availability: 'available',
  });
  const firstTab = {
    id: 'file-a',
    kind: 'file',
    title: 'a.ts',
    status: 'ready',
    workspaceId: workspace.id,
    relativePath: 'a.ts',
    viewMode: 'preview',
    createdAt: new Date(0).toISOString(),
  } as const;
  const secondTab = {
    id: 'file-b',
    kind: 'file',
    title: 'b.ts',
    status: 'ready',
    workspaceId: workspace.id,
    relativePath: 'b.ts',
    viewMode: 'preview',
    createdAt: new Date(0).toISOString(),
  } as const;
  const session = insertWorkspaceTab(
    insertWorkspaceTab(emptyWorkspaceSession(workspace.id), secondTab),
    firstTab,
  );
  let firstRead = true;
  let releaseFirst!: (session: WorkspaceSession) => void;
  const pendingFirst = new Promise<WorkspaceSession>((resolve) => {
    releaseFirst = resolve;
  });
  const workspaceWrites: WorkspaceSession[] = [];

  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      hearth: {
        getWorkspaceSession: async () => {
          if (firstRead) {
            firstRead = false;
            return pendingFirst;
          }
          return session;
        },
        updateApplicationSession: async (value: unknown) => value,
        updateWorkspaceSession: async (value: WorkspaceSession) => {
          workspaceWrites.push(value);
          return value;
        },
        files: {
          read: async () => {
            throw new Error('not needed');
          },
        },
      },
    },
  });
  useAppStore.setState({
    projects: [{ project, workspaces: [workspace] }],
    application: ApplicationSessionSchema.parse({
      schemaVersion: 1,
      currentProjectId: project.id,
      currentWorkspaceId: null,
      currentView: 'workspace',
      standaloneChatStatus: 'placeholder',
      updatedAt: new Date(0).toISOString(),
    }),
    workspaceSession: undefined,
  });

  try {
    const first = openTerminalWorkspaceTarget({
      status: 'resolved',
      kind: 'file',
      scope: 'workspace',
      resolutionId: TerminalLinkResolutionIdSchema.parse('00000000-0000-4000-8000-000000000002'),
      workspaceId: workspace.id,
      relativePath: 'a.ts',
    });
    await Promise.resolve();
    await openTerminalWorkspaceTarget({
      status: 'resolved',
      kind: 'file',
      scope: 'workspace',
      resolutionId: TerminalLinkResolutionIdSchema.parse('00000000-0000-4000-8000-000000000003'),
      workspaceId: workspace.id,
      relativePath: 'b.ts',
    });
    releaseFirst(session);
    await first;

    expect(workspaceWrites.map(({ activeTabId }) => activeTabId)).toEqual(['file-b']);
  } finally {
    if (previousWindow === undefined) delete (globalThis as { window?: Window }).window;
    else Object.defineProperty(globalThis, 'window', { configurable: true, value: previousWindow });
  }
});
