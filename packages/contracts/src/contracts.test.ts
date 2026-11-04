import { describe, expect, test } from 'bun:test';
import {
  ApplicationSessionSchema,
  AvailableExternalApplicationSchema,
  BrowserPreviewFrameSchema,
  ChatDraftDocumentSchema,
  ChatResourceSchema,
  ChatActionResultSchema,
  OpenWithApplicationInputSchema,
  DirectoryEntrySchema,
  FileCreateOutcomeSchema,
  FileRenameOutcomeSchema,
  FileSearchInputSchema,
  FileSearchResultSchema,
  GitChangedEventSchema,
  GitChangeInputSchema,
  GitCompareInputSchema,
  GitCompareResultSchema,
  GitDiffSourceSchema,
  GitDiffTabSchema,
  GitHistoryInputSchema,
  GitHistoryItemSchema,
  GitTagCreateInputSchema,
  PlaceholderTabSchema,
  ProjectAddResultSchema,
  ProjectCloneInputSchema,
  ProjectCreateInputSchema,
  parseRuntimeResult,
  ProviderAccountStateSchema,
  ProviderAuthSchema,
  ProviderModelSchema,
  RUNTIME_PROTOCOL_VERSION,
  RuntimeReadyEventSchema,
  RuntimeRequestSchema,
  RuntimeResponseSchema,
  RuntimeWireMessageSchema,
  ScriptCreateInputSchema,
  ScriptRunSchema,
  TerminalAgentProviderSessionSchema,
  TerminalLinkTargetSchema,
  TerminalTabSchema,
  WorkspaceSessionSchema,
} from './index';
import { ProjectUpdateInputSchema, WorkspaceIdSchema } from './workspace';
import { ChatTabCreateInputSchema, ChatTabOpenInputSchema } from './chat';

describe('runtime contracts', () => {
  const operationId = '00000000-0000-4000-8000-000000000001';

  test('recovers drafts only for writable unstaged Git diffs', () => {
    const shared = {
      id: 'diff-1',
      kind: 'git-diff' as const,
      title: 'file.ts',
      status: 'ready' as const,
      workspaceId: 'workspace-1',
      createdAt: new Date(0).toISOString(),
      dirtyDraftContent: 'draft',
      diskBaseline: { kind: 'missing' as const },
    };
    expect(
      GitDiffTabSchema.parse({
        ...shared,
        source: { kind: 'status', area: 'unstaged', path: 'file.ts' },
      }),
    ).toMatchObject({
      dirtyDraftContent: 'draft',
      diskBaseline: { kind: 'missing' },
    });
    expect(
      GitDiffTabSchema.parse({
        ...shared,
        source: { kind: 'status', area: 'staged', path: 'file.ts' },
      }),
    ).not.toHaveProperty('dirtyDraftContent');
  });

  test('rejects Git helper, option, embedded password, and relative clone inputs', () => {
    for (const remoteUrl of [
      'ext::sh -c exploit',
      'hg::https://example.com/repository',
      '--upload-pack=malicious',
      'https://user:secret@example.com/repository.git',
      'ftp://example.com/repository.git',
      'https://github.com/',
      'https://github.com/acme/bad%ZZ.git',
      'https://github.com/acme/CON.git',
      'https://github.com/acme/trailing-dot..git',
    ]) {
      expect(
        ProjectCloneInputSchema.safeParse({
          operationId,
          remoteUrl,
          parentPath: '/tmp',
        }).success,
      ).toBeFalse();
    }
    expect(
      ProjectCloneInputSchema.safeParse({
        operationId,
        remoteUrl: 'https://example.com/repository.git',
        parentPath: 'relative',
      }).success,
    ).toBeFalse();
    expect(
      ProjectCloneInputSchema.safeParse({
        operationId: 'not-an-operation-id',
        remoteUrl: 'https://example.com/repository.git',
        parentPath: '/tmp',
      }).success,
    ).toBeFalse();
  });

  test('limits Renderer-visible Provider authentication metadata to presentation fields', () => {
    expect(
      ProviderAuthSchema.parse({
        status: 'authenticated',
        account: 'developer@example.com',
        label: 'ChatGPT Pro 5x Subscription',
        token: 'not-forwarded',
      }),
    ).toEqual({
      status: 'authenticated',
      account: 'developer@example.com',
      label: 'ChatGPT Pro 5x Subscription',
    });
    expect(
      ProviderAuthSchema.safeParse({ status: 'authenticated', account: 'x'.repeat(321) }).success,
    ).toBeFalse();
    expect(ProviderAuthSchema.parse({ status: 'not_required' })).toEqual({
      status: 'not_required',
    });
  });

  test('keeps managed Provider account credentials out of Renderer-safe state', () => {
    const parsed = ProviderAccountStateSchema.parse({
      providerInstanceId: 'codex',
      provider: 'codex',
      activeAccountId: 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa',
      systemDefault: { authStatus: 'unknown' },
      accounts: [
        {
          accountId: 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa',
          providerInstanceId: 'codex',
          provider: 'codex',
          email: 'person@example.com',
          authStatus: 'authenticated',
          createdAt: '2026-09-26T00:00:00.000Z',
          updatedAt: '2026-09-26T00:00:00.000Z',
          lastAuthenticatedAt: '2026-09-26T00:00:00.000Z',
          authPath: '/secret/path',
          token: 'secret',
        },
      ],
    });
    expect(parsed.accounts[0]).not.toHaveProperty('authPath');
    expect(parsed.accounts[0]).not.toHaveProperty('token');
    expect(parsed.systemDefault).toEqual({
      authStatus: 'unknown',
      email: null,
      label: null,
    });
  });

  test('keeps external application launch details out of the transport interface', () => {
    expect(
      AvailableExternalApplicationSchema.safeParse({
        id: 'zed',
        label: 'Zed',
        category: 'editor',
        iconDataUrl: null,
      }).success,
    ).toBeTrue();
    expect(
      AvailableExternalApplicationSchema.safeParse({
        id: 'zed',
        label: 'Zed',
        category: 'editor',
        iconDataUrl: null,
        command: '/bin/sh',
      }).success,
    ).toBeFalse();
    expect(
      RuntimeRequestSchema.safeParse({
        kind: 'request',
        id: 'open',
        method: 'files.resolveNativeTarget',
        params: {
          workspaceId: 'workspace-1',
          relativePath: 'src/index.ts',
          purpose: 'open',
        },
      }).success,
    ).toBeTrue();
    expect(
      OpenWithApplicationInputSchema.safeParse({
        workspaceId: 'workspace-1',
        relativePath: 'src/index.ts',
        applicationId: 'zed',
        command: '/bin/sh',
      }).success,
    ).toBeFalse();
  });

  test('rejects agent identities that could be interpreted as argv or control data', () => {
    const parse = (id: string) =>
      TerminalAgentProviderSessionSchema.safeParse({ key: 'session_id', id }).success;
    expect(parse('session-1')).toBeTrue();
    expect(parse('-resume')).toBeFalse();
    expect(parse('   ')).toBeFalse();
    expect(parse('session\ncommand')).toBeFalse();
  });
});
