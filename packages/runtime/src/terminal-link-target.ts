import { realpath, stat } from 'node:fs/promises';
import { homedir } from 'node:os';
import { isAbsolute, relative, resolve, sep } from 'node:path';
import { fileURLToPath } from 'node:url';
import type { TerminalLinkTarget, Workspace, WorkspaceId } from '@hearth/contracts';

export type TerminalLinkCandidateClassification =
  | { status: 'unavailable' }
  | { status: 'external-candidate'; scope: 'external' }
  | {
      status: 'resolved';
      kind: 'workspace' | 'file' | 'directory';
      scope: 'workspace';
      workspaceId: WorkspaceId;
      relativePath?: string;
    };

/** Classifies Workspace links while treating every other lexical path as an opaque external candidate. */
export async function classifyTerminalLinkTarget(
  pathText: string,
  cwd: string,
  workspaces: readonly Workspace[],
): Promise<TerminalLinkCandidateClassification> {
  const candidate = resolveLinkCandidate(pathText, cwd);
  if (!candidate) return { status: 'unavailable' };
  const workspaceRoots = await Promise.all(
    workspaces.flatMap((workspace) => [
      Promise.resolve({ workspace, root: resolve(workspace.path) }),
      realpath(workspace.path)
        .then((root) => ({ workspace, root }))
        .catch(() => undefined),
    ]),
  );
  const lexicalMatch = workspaceRoots
    .filter((entry): entry is { workspace: Workspace; root: string } => Boolean(entry))
    .some(({ root }) => isContainedPath(root, candidate));
  if (!lexicalMatch) return { status: 'external-candidate', scope: 'external' };

  const resolved = await resolveTerminalLinkTarget(pathText, cwd, workspaces);
  if (resolved.status !== 'resolved') return { status: 'external-candidate', scope: 'external' };
  if (resolved.scope === 'external') return { status: 'external-candidate', scope: 'external' };
  return {
    status: 'resolved',
    kind: resolved.kind,
    scope: 'workspace',
    workspaceId: resolved.workspaceId,
    ...(resolved.relativePath === undefined ? {} : { relativePath: resolved.relativePath }),
  };
}

/** Resolves an existing local path and classifies it against registered Workspace roots. */
export async function resolveTerminalLinkTarget(
  pathText: string,
  cwd: string,
  workspaces: readonly Workspace[],
): Promise<TerminalLinkTarget> {
  let candidate = resolveLinkCandidate(pathText, cwd);
  if (!candidate) return { status: 'unavailable' };
  try {
    candidate = await realpath(candidate);
  } catch {
    return { status: 'unavailable' };
  }

  const details = await stat(candidate).catch(() => undefined);
  if (!details?.isFile() && !details?.isDirectory()) return { status: 'unavailable' };

  const roots = await Promise.all(
    workspaces.map(async (workspace) => ({
      workspace,
      root: await realpath(workspace.path).catch(() => undefined),
    })),
  );
  const match = roots
    .filter((entry): entry is { workspace: Workspace; root: string } => Boolean(entry.root))
    .filter(({ root }) => isContainedPath(root, candidate))
    .sort((left, right) => right.root.length - left.root.length)[0];
  if (!match) {
    return {
      status: 'resolved',
      kind: details.isDirectory() ? 'directory' : 'file',
      scope: 'external',
      absolutePath: candidate,
    };
  }
  const relativePath = relative(match.root, candidate).split(sep).join('/');
  return {
    status: 'resolved',
    kind: relativePath ? (details.isDirectory() ? 'directory' : 'file') : 'workspace',
    scope: 'workspace',
    absolutePath: candidate,
    workspaceId: match.workspace.id,
    ...(relativePath ? { relativePath } : {}),
  };
}

function resolveLinkCandidate(pathText: string, cwd: string): string | undefined {
  try {
    if (pathText.startsWith('file://')) return fileURLToPath(pathText);
    if (pathText === '~') return homedir();
    if (pathText.startsWith(`~${sep}`) || pathText.startsWith('~/'))
      return resolve(homedir(), pathText.slice(2));
    return isAbsolute(pathText) ? resolve(pathText) : resolve(cwd, pathText);
  } catch {
    return undefined;
  }
}

function isContainedPath(root: string, candidate: string): boolean {
  const relativePath = relative(root, candidate);
  return (
    relativePath === '' ||
    (relativePath !== '..' && !relativePath.startsWith(`..${sep}`) && !isAbsolute(relativePath))
  );
}
