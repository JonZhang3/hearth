import { describe, expect, test } from 'bun:test';

import {
  TerminalResolveLinkTargetParamsSchema,
  TerminalSessionIdSchema,
  WorkspaceIdSchema,
  type TerminalLinkTarget,
} from '@hearth/contracts';

import {
  TerminalLinkAccessController,
  isDescendantOrEqual,
  isExecutableTarget,
  type TerminalLinkAccessDependencies,
  type TerminalLinkConfirmation,
  type TerminalLinkTargetMetadata,
} from '../src/main/terminal-link-access';

const sessionId = TerminalSessionIdSchema.parse('session-1');
const workspaceId = WorkspaceIdSchema.parse('workspace-1');
const params = TerminalResolveLinkTargetParamsSchema.parse({
  sessionId,
  pathText: '/outside/report.txt',
  resolutionId: '00000000-0000-4000-8000-000000000001',
});

describe('Terminal link native access', () => {
  test('authorizes an external parent directory once for one Terminal session', async () => {
    const fixture = createFixture({
      target: externalTarget('/outside/report.txt', 'file'),
      metadata: metadata('/outside/report.txt', 'file'),
    });

    await expect(fixture.controller.open(params)).resolves.toBe('opened');
    await expect(fixture.controller.open(params)).resolves.toBe('opened');

    expect(fixture.confirmations).toEqual([
      {
        kind: 'authorize-directory',
        directoryPath: '/outside',
        targetPath: '/outside/report.txt',
      },
    ]);
    expect(fixture.openedPaths).toEqual(['/outside/report.txt', '/outside/report.txt']);
  });

  test('does not grant or open an external target when native confirmation is cancelled', async () => {
    const fixture = createFixture({
      target: externalTarget('/outside/report.txt', 'file'),
      metadata: metadata('/outside/report.txt', 'file'),
      confirm: false,
    });

    await expect(fixture.controller.open(params)).resolves.toBe('cancelled');
    await expect(fixture.controller.open(params)).resolves.toBe('cancelled');

    expect(fixture.confirmations).toHaveLength(2);
    expect(fixture.openedPaths).toEqual([]);
  });

  test('scopes grants to one session and revokes them when that Terminal exits', async () => {
    const fixture = createFixture({
      target: externalTarget('/outside/report.txt', 'file'),
      metadata: metadata('/outside/report.txt', 'file'),
    });
    const otherParams = { ...params, sessionId: TerminalSessionIdSchema.parse('session-2') };

    await fixture.controller.open(params);
    await fixture.controller.open(otherParams);
    fixture.controller.revokeSession(sessionId);
    await fixture.controller.open(params);

    expect(fixture.confirmations).toHaveLength(3);
  });

  test('requires every application launch to be confirmed and includes trusted identity data', async () => {
    const fixture = createFixture({
      target: externalTarget('/Applications/Editor.app', 'directory'),
      metadata: metadata('/Applications/Editor.app', 'directory'),
      application: { name: 'Editor', icon: 'system-icon' },
    });
    const applicationParams = { ...params, pathText: '/Applications/Editor.app' };

    await fixture.controller.open(applicationParams);
    await fixture.controller.open(applicationParams);

    expect(fixture.confirmations).toEqual([
      {
        kind: 'open-application',
        targetPath: '/Applications/Editor.app',
        applicationName: 'Editor',
        applicationIcon: 'system-icon',
        directoryPath: '/Applications/Editor.app',
      },
      {
        kind: 'open-application',
        targetPath: '/Applications/Editor.app',
        applicationName: 'Editor',
        applicationIcon: 'system-icon',
      },
    ]);
  });

  test('re-resolves Workspace targets through FileManager and never trusts their absolute path', async () => {
    const fixture = createFixture({
      target: {
        status: 'resolved',
        scope: 'workspace',
        kind: 'file',
        absolutePath: '/forged/report.txt',
        workspaceId,
        relativePath: 'report.txt',
      },
      metadata: metadata('/workspace/report.txt', 'file'),
      workspacePath: '/workspace/report.txt',
    });

    await fixture.controller.open(params);

    expect(fixture.workspaceResolutions).toEqual(['report.txt', 'report.txt']);
    expect(fixture.confirmations).toEqual([]);
    expect(fixture.openedPaths).toEqual(['/workspace/report.txt']);
  });

  test('fails closed when the resolved target changes while confirmation is open', async () => {
    let resolution = 0;
    const fixture = createFixture({
      target: () =>
        resolution++ === 0
          ? externalTarget('/outside/report.txt', 'file')
          : externalTarget('/outside/changed.txt', 'file'),
      metadata: (path) => metadata(path, 'file'),
    });

    await expect(fixture.controller.open(params)).rejects.toThrow('changed');
    expect(fixture.openedPaths).toEqual([]);
  });

  test('rejects a same-path replacement that changes identity and executable risk', async () => {
    let inspection = 0;
    const fixture = createFixture({
      target: externalTarget('/outside/report.txt', 'file'),
      metadata: () =>
        inspection++ === 0
          ? metadata('/outside/report.txt', 'file', 0o100644, 1, 10)
          : metadata('/outside/report.txt', 'file', 0o100755, 1, 11),
    });

    await expect(fixture.controller.open(params)).rejects.toThrow('changed');
    expect(fixture.openedPaths).toEqual([]);
    await fixture.controller.open(params);
    expect(fixture.confirmations).toHaveLength(2);
  });

  test('coalesces concurrent native confirmations for the same target', async () => {
    let release: ((value: boolean) => void) | undefined;
    const fixture = createFixture({
      target: externalTarget('/outside/report.txt', 'file'),
      metadata: metadata('/outside/report.txt', 'file'),
      confirm: () =>
        new Promise<boolean>((resolve) => {
          release = resolve;
        }),
    });

    const first = fixture.controller.open(params);
    const second = fixture.controller.open(params);
    await Bun.sleep(0);
    expect(fixture.confirmations).toHaveLength(1);
    release?.(true);
    await Promise.all([first, second]);
  });

  test('uses exact containment and platform executable rules', () => {
    expect(isDescendantOrEqual('/workspace/..config/file', '/workspace')).toBe(true);
    expect(isDescendantOrEqual('/workspace-other/file', '/workspace')).toBe(false);
    expect(isExecutableTarget(metadata('/tmp/tool', 'file', 0o100755), 'linux')).toBe(true);
    expect(isExecutableTarget(metadata('C:\\Tools\\setup.exe', 'file'), 'win32')).toBe(true);
    expect(isExecutableTarget(metadata('/Applications/Editor.app', 'directory'), 'darwin')).toBe(
      true,
    );
  });
});

function createFixture(input: {
  target: TerminalLinkTarget | (() => TerminalLinkTarget);
  metadata: TerminalLinkTargetMetadata | ((path: string) => TerminalLinkTargetMetadata);
  workspacePath?: string;
  application?: { name: string; icon?: string };
  confirm?: boolean | (() => Promise<boolean>);
}) {
  const confirmations: Array<TerminalLinkConfirmation<string>> = [];
  const openedPaths: string[] = [];
  const workspaceResolutions: string[] = [];
  const dependencies: TerminalLinkAccessDependencies<string> = {
    platform: 'darwin',
    resolveTarget: async () => (typeof input.target === 'function' ? input.target() : input.target),
    resolveWorkspaceTarget: async (_workspaceId, relativePath) => {
      workspaceResolutions.push(relativePath);
      return { absolutePath: input.workspacePath ?? '/workspace/report.txt', kind: 'file' };
    },
    inspectTarget: async (path) =>
      typeof input.metadata === 'function' ? input.metadata(path) : input.metadata,
    describeApplication: async () => input.application,
    confirm: async (request) => {
      confirmations.push(request);
      return typeof input.confirm === 'function' ? input.confirm() : (input.confirm ?? true);
    },
    openPath: async (path) => {
      openedPaths.push(path);
      return '';
    },
  };
  return {
    controller: new TerminalLinkAccessController(dependencies),
    confirmations,
    openedPaths,
    workspaceResolutions,
  };
}

function externalTarget(absolutePath: string, kind: 'file' | 'directory'): TerminalLinkTarget {
  return { status: 'resolved', scope: 'external', kind, absolutePath };
}

function metadata(
  absolutePath: string,
  kind: 'file' | 'directory',
  mode = kind === 'file' ? 0o100644 : 0o040755,
  device = 1,
  inode = 1,
): TerminalLinkTargetMetadata {
  return { absolutePath, kind, device, inode, mode };
}
