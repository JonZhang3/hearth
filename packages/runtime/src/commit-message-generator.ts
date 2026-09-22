import {
  CancelCommitMessageGenerationResultSchema,
  GenerateCommitMessageResultSchema,
  type CancelCommitMessageGenerationResult,
  type GenerateCommitMessageResult,
  type WorkspaceId,
} from '@hearth/contracts';

import { HearthRuntimeError } from './errors.ts';
import type { GitManager } from './git-manager.ts';
import type { ProviderRegistry } from './provider-registry.ts';

/** Generates complete commit-message text from Runtime-owned Git context and Provider selection. */
export class CommitMessageGenerator {
  private readonly activeWorkspaces = new Map<WorkspaceId, AbortController>();

  constructor(
    private readonly providers: ProviderRegistry,
    private readonly git: GitManager,
  ) {}

  async generate(
    workspaceId: WorkspaceId,
    scope: 'auto' | 'staged' | 'working-tree' = 'auto',
  ): Promise<GenerateCommitMessageResult> {
    if (this.activeWorkspaces.has(workspaceId)) {
      throw new HearthRuntimeError(
        'TEXT_GENERATION_BUSY',
        'Commit-message generation is already running for this Workspace.',
        true,
      );
    }
    const controller = new AbortController();
    this.activeWorkspaces.set(workspaceId, controller);
    let rejectContextCancellation!: (reason: unknown) => void;
    const contextCancellation = new Promise<never>((_resolve, reject) => {
      rejectContextCancellation = reject;
    });
    void contextCancellation.catch(() => undefined);
    const handleContextAbort = (): void => {
      rejectContextCancellation(
        new HearthRuntimeError(
          'TEXT_GENERATION_CANCELLED',
          'Commit-message generation was cancelled.',
          true,
        ),
      );
    };
    controller.signal.addEventListener('abort', handleContextAbort, { once: true });
    try {
      const settings = this.providers.getApplicationSettings();
      const selection = this.providers.resolveCommitMessageSelection();
      if (!selection)
        throw new HearthRuntimeError(
          'MODEL_NOT_FOUND',
          'Select an available commit-message model in Settings.',
        );
      const workspace = this.git.getWorkspacePath(workspaceId);
      const context = await Promise.race([
        this.git.commitMessageContext(workspaceId, scope, controller.signal),
        contextCancellation,
      ]);
      const response = await this.providers.generateText(
        selection,
        workspace,
        buildPrompt(context, settings.commitMessagePrompt),
        controller.signal,
      );
      return GenerateCommitMessageResultSchema.parse({
        status: 'completed',
        message: normalizeMessage(response),
        source: context.source,
      });
    } catch (error) {
      if (
        controller.signal.aborted ||
        (error instanceof HearthRuntimeError && error.code === 'TEXT_GENERATION_CANCELLED')
      ) {
        return GenerateCommitMessageResultSchema.parse({ status: 'cancelled' });
      }
      throw error;
    } finally {
      controller.signal.removeEventListener('abort', handleContextAbort);
      if (this.activeWorkspaces.get(workspaceId) === controller)
        this.activeWorkspaces.delete(workspaceId);
    }
  }

  /** Cancels only the temporary generation session owned by the requested Workspace. */
  cancel(workspaceId: WorkspaceId): CancelCommitMessageGenerationResult {
    const controller = this.activeWorkspaces.get(workspaceId);
    if (!controller) return CancelCommitMessageGenerationResultSchema.parse({ cancelled: false });
    controller.abort();
    return CancelCommitMessageGenerationResultSchema.parse({ cancelled: true });
  }
}

/** Combines fixed safety constraints, the user's writing instructions, and Runtime-owned Git context. */
function buildPrompt(
  context: {
    source: 'staged' | 'working-tree';
    branch: string | null;
    summary: string;
    patch: string;
  },
  writingInstructions: string,
): string {
  return [
    'Write a Git commit message for the supplied changes.',
    'Do not use tools, inspect files, or modify the workspace. Use only the supplied context.',
    'Return only the complete commit message as plain text. Do not return JSON or wrap the message in Markdown.',
    `Writing instructions:\n${writingInstructions}`,
    `Branch: ${context.branch ?? '(detached)'}`,
    `Change source: ${context.source}`,
    `Summary:\n${context.summary || '(not available)'}`,
    `Patch:\n${context.patch}`,
  ].join('\n\n');
}

/** Removes only surrounding whitespace so the Provider controls the complete commit-message format. */
function normalizeMessage(value: string): string {
  const message = value.trim();
  if (!message)
    throw new HearthRuntimeError(
      'TEXT_GENERATION_INVALID',
      'The Provider returned an empty commit message.',
      true,
    );
  return message;
}
