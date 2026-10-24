import { describe, expect, test } from 'bun:test';
import { WorkspaceIdSchema } from '@hearth/contracts';

import { CommitMessageGenerator } from './commit-message-generator.ts';
import { HearthRuntimeError } from './errors.ts';
import type { GitManager } from './git-manager.ts';
import type { ProviderRegistry } from './provider-registry.ts';
import type { CommitMessageTextGenerator } from './commit-message-text-generator.ts';

const workspaceId = WorkspaceIdSchema.parse('10000000-0000-4000-8000-000000000001');

function createGenerator(providers: ProviderRegistry, git: GitManager): CommitMessageGenerator {
  const providerDouble = providers as unknown as {
    resolveCommitMessageLaunch?: (selection: unknown) => unknown;
  };
  providerDouble.resolveCommitMessageLaunch ??= (selection) => ({ selection });
  const textGenerator = {
    generate: async (_launch: unknown, cwd: string, prompt: string, signal: AbortSignal) =>
      (
        providers as unknown as {
          generateText: (
            selection: unknown,
            cwd: string,
            prompt: string,
            signal: AbortSignal,
          ) => Promise<string>;
        }
      ).generateText(undefined, cwd, prompt, signal),
  } as CommitMessageTextGenerator;
  return new CommitMessageGenerator(providers, git, textGenerator);
}

describe('commit message generation', () => {
  test('uses Runtime-owned context and preserves complete plain-text output', async () => {
    let prompt = '';
    const providers = {
      getApplicationSettings: () => ({
        checkForUpdates: true,
        commitMessageModel: { instanceId: 'codex', model: 'gpt-5' },
        commitMessagePrompt: 'Use a Conventional Commit subject.',
      }),
      resolveCommitMessageSelection: () => ({ instanceId: 'codex', model: 'gpt-5' }),
      generateText: async (_selection: unknown, _cwd: string, input: string) => {
        prompt = input;
        return '  Update Provider settings.\n\nKeep the configuration consistent.  ';
      },
    } as unknown as ProviderRegistry;
    const git = {
      getWorkspacePath: () => '/trusted/workspace',
      commitMessageContext: async () => ({
        source: 'staged' as const,
        branch: 'feature/provider-settings',
        summary: '1 file changed',
        patch: 'diff --git a/a.ts b/a.ts',
      }),
    } as unknown as GitManager;

    await expect(createGenerator(providers, git).generate(workspaceId)).resolves.toEqual({
      status: 'completed',
      message: 'Update Provider settings.\n\nKeep the configuration consistent.',
    });
    expect(prompt).toContain('Branch: feature/provider-settings');
    expect(prompt).toContain('Additional user prompt:\nUse a Conventional Commit subject.');
    expect(prompt).toContain('Use only the staged changes below as context.');
    expect(prompt).toContain('Return only the commit message text.');
    expect(prompt).not.toContain('one JSON object');
  });

  test('requires an explicit commit-message model', async () => {
    const providers = {
      getApplicationSettings: () => ({
        checkForUpdates: true,
        commitMessageModel: null,
        commitMessagePrompt: 'Write a concise subject.',
      }),
      resolveCommitMessageSelection: () => null,
    } as unknown as ProviderRegistry;
    const git = {} as GitManager;

    await expect(createGenerator(providers, git).generate(workspaceId)).rejects.toMatchObject({
      code: 'MODEL_NOT_FOUND',
    });
  });

  test('cancels only the active generation for the requested Workspace', async () => {
    let activeSignal: AbortSignal | undefined;
    let resolveStarted!: () => void;
    const started = new Promise<void>((resolve) => {
      resolveStarted = resolve;
    });
    const providers = {
      getApplicationSettings: () => ({
        checkForUpdates: true,
        commitMessageModel: { instanceId: 'codex', model: 'gpt-5' },
        commitMessagePrompt: 'Write a concise subject.',
      }),
      resolveCommitMessageSelection: () => ({ instanceId: 'codex', model: 'gpt-5' }),
      generateText: async (
        _selection: unknown,
        _cwd: string,
        _prompt: string,
        signal: AbortSignal,
      ) => {
        activeSignal = signal;
        resolveStarted();
        return new Promise<string>((_resolve, reject) => {
          signal.addEventListener(
            'abort',
            () => reject(new HearthRuntimeError('TEXT_GENERATION_CANCELLED', 'cancelled')),
            { once: true },
          );
        });
      },
    } as unknown as ProviderRegistry;
    const git = {
      getWorkspacePath: () => '/trusted/workspace',
      commitMessageContext: async () => ({
        source: 'staged' as const,
        branch: 'main',
        summary: '',
        patch: '',
      }),
    } as unknown as GitManager;
    const generator = createGenerator(providers, git);

    const generation = generator.generate(workspaceId);
    await started;

    expect(generator.cancel(workspaceId)).toEqual({ cancelled: true });
    expect(activeSignal?.aborted).toBe(true);
    await expect(generation).resolves.toEqual({ status: 'cancelled' });
    expect(generator.cancel(workspaceId)).toEqual({ cancelled: false });
  });

  test('settles cancellation while Git context collection is still pending', async () => {
    let contextSignal: AbortSignal | undefined;
    let resolveContextStarted!: () => void;
    const contextStarted = new Promise<void>((resolve) => {
      resolveContextStarted = resolve;
    });
    let providerCalls = 0;
    const providers = {
      getApplicationSettings: () => ({
        checkForUpdates: true,
        commitMessageModel: { instanceId: 'codex', model: 'gpt-5' },
        commitMessagePrompt: 'Write a concise subject.',
      }),
      resolveCommitMessageSelection: () => ({ instanceId: 'codex', model: 'gpt-5' }),
      generateText: async () => {
        providerCalls += 1;
        return 'Unexpected';
      },
    } as unknown as ProviderRegistry;
    const git = {
      getWorkspacePath: () => '/trusted/workspace',
      commitMessageContext: (_workspaceId: unknown, _scope: unknown, signal: AbortSignal) => {
        contextSignal = signal;
        resolveContextStarted();
        return new Promise<never>(() => undefined);
      },
    } as unknown as GitManager;
    const generator = createGenerator(providers, git);

    const generation = generator.generate(workspaceId);
    await contextStarted;

    expect(generator.cancel(workspaceId)).toEqual({ cancelled: true });
    await expect(generation).resolves.toEqual({ status: 'cancelled' });
    expect(contextSignal?.aborted).toBe(true);
    expect(providerCalls).toBe(0);
  });

  test('preserves Git context failures when generation was not cancelled', async () => {
    const providers = {
      getApplicationSettings: () => ({
        checkForUpdates: true,
        commitMessageModel: { instanceId: 'codex', model: 'gpt-5' },
        commitMessagePrompt: 'Write a concise subject.',
      }),
      resolveCommitMessageSelection: () => ({ instanceId: 'codex', model: 'gpt-5' }),
    } as unknown as ProviderRegistry;
    const git = {
      getWorkspacePath: () => '/trusted/workspace',
      commitMessageContext: async () => {
        throw new HearthRuntimeError('GIT_OPERATION_FAILED', 'Git failed.');
      },
    } as unknown as GitManager;

    await expect(createGenerator(providers, git).generate(workspaceId)).rejects.toMatchObject({
      code: 'GIT_OPERATION_FAILED',
    });
  });

  test('rejects an empty plain-text response', async () => {
    const providers = {
      getApplicationSettings: () => ({
        checkForUpdates: true,
        commitMessageModel: { instanceId: 'codex', model: 'gpt-5' },
        commitMessagePrompt: 'Write a concise message.',
      }),
      resolveCommitMessageSelection: () => ({ instanceId: 'codex', model: 'gpt-5' }),
      generateText: async () => ' \n ',
    } as unknown as ProviderRegistry;
    const git = {
      getWorkspacePath: () => '/trusted/workspace',
      commitMessageContext: async () => ({
        source: 'staged' as const,
        branch: 'main',
        summary: '',
        patch: 'diff',
      }),
    } as unknown as GitManager;

    await expect(createGenerator(providers, git).generate(workspaceId)).rejects.toMatchObject({
      code: 'TEXT_GENERATION_INVALID',
    });
  });

  test('bounds staged patches and cleans one-shot CLI framing', async () => {
    let prompt = '';
    const providers = {
      getApplicationSettings: () => ({
        checkForUpdates: true,
        commitMessageModel: { instanceId: 'pi', model: 'model' },
        commitMessagePrompt: '',
      }),
      resolveCommitMessageSelection: () => ({ instanceId: 'pi', model: 'model' }),
      generateText: async (_selection: unknown, _cwd: string, input: string) => {
        prompt = input;
        return 'Generating...\r\n```text\r\n- Improve generation.\r\n\r\nKeep it isolated.\r\n```';
      },
    } as unknown as ProviderRegistry;
    const patch = [
      `diff --git a/large-a b/large-a\n${'a'.repeat(150_000)}`,
      `diff --git a/large-b b/large-b\n${'b'.repeat(150_000)}`,
    ].join('\n');
    const git = {
      getWorkspacePath: () => '/trusted/workspace',
      commitMessageContext: async () => ({
        source: 'staged' as const,
        branch: 'main',
        summary: 'M\tlarge-a\nM\tlarge-b',
        patch,
      }),
    } as unknown as GitManager;

    await expect(createGenerator(providers, git).generate(workspaceId)).resolves.toEqual({
      status: 'completed',
      message: '- Improve generation.\n\nKeep it isolated.',
    });
    expect(Buffer.byteLength(prompt, 'utf8')).toBeLessThan(204_000);
    expect(prompt).toContain('diff --git a/large-a');
    expect(prompt).toContain('diff --git a/large-b');
  });

  test.each([
    `${'a'.repeat(71)}🐛 preserve the complete subject.\n\nBREAKING CHANGE: remove the legacy API.`,
    '✨ feat(runtime): 支持生成完整的提交说明。\n\n- 保留中文和 emoji。\n\n\nRefs: #123',
    'Thinking indicators now reflect provider activity.\nKeep this line adjacent.',
    'Generating commit messages now preserves punctuation.\n\nKeep the original subject.',
    '1. Update runtime behavior.\n2. Preserve numbered formatting.',
  ])('preserves generated content without imposing a subject format: %s', async (message) => {
    const providers = {
      getApplicationSettings: () => ({ commitMessagePrompt: 'Preserve my chosen format.' }),
      resolveCommitMessageSelection: () => ({ instanceId: 'pi', model: 'model' }),
      generateText: async () => `  ${message}  `,
    } as unknown as ProviderRegistry;
    const git = {
      getWorkspacePath: () => '/trusted/workspace',
      commitMessageContext: async () => ({
        source: 'working-tree',
        branch: null,
        summary: 'M\truntime.ts',
        patch: 'diff --git a/runtime.ts b/runtime.ts',
      }),
    } as unknown as GitManager;

    await expect(createGenerator(providers, git).generate(workspaceId)).resolves.toEqual({
      status: 'completed',
      message,
    });
  });
});
