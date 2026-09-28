import {
  CancelCommitMessageGenerationResultSchema,
  GenerateCommitMessageResultSchema,
  type CancelCommitMessageGenerationResult,
  type GenerateCommitMessageResult,
  type WorkspaceId,
} from '@hearth/contracts';

import { HearthRuntimeError } from './errors.ts';
import { truncateUtf8, type GitManager } from './git-manager.ts';
import type { ProviderRegistry } from './provider-registry.ts';
import {
  cancelledError,
  type CommitMessageTextGenerator,
} from './commit-message-text-generator.ts';

const COMMIT_MESSAGE_PATCH_BUDGET = 200_000;

/** Generates complete commit-message text from Runtime-owned Git context and Provider selection. */
export class CommitMessageGenerator {
  private readonly activeWorkspaces = new Map<WorkspaceId, AbortController>();

  constructor(
    private readonly providers: ProviderRegistry,
    private readonly git: GitManager,
    private readonly textGenerator: CommitMessageTextGenerator,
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
    const handleContextAbort = (): void => rejectContextCancellation(cancelledError());
    controller.signal.addEventListener('abort', handleContextAbort, { once: true });
    try {
      const settings = this.providers.getApplicationSettings();
      const selection = this.providers.resolveCommitMessageSelection();
      if (!selection)
        throw new HearthRuntimeError(
          'MODEL_NOT_FOUND',
          'Select an available commit-message model in Settings.',
        );
      const launch = this.providers.resolveCommitMessageLaunch(selection);
      const workspace = this.git.getWorkspacePath(workspaceId);
      const context = await Promise.race([
        this.git.commitMessageContext(workspaceId, scope, controller.signal),
        contextCancellation,
      ]);
      const response = await this.textGenerator.generate(
        launch,
        workspace,
        buildPrompt(context, settings.commitMessagePrompt),
        controller.signal,
      );
      return GenerateCommitMessageResultSchema.parse({
        status: 'completed',
        message: normalizeMessage(response),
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

/** Combines fixed commit rules, optional user instructions, and the selected Git context. */
function buildPrompt(
  context: {
    source: 'staged' | 'working-tree';
    branch: string | null;
    summary: string;
    patch: string;
  },
  writingInstructions: string,
): string {
  const base = [
    'You are generating a single git commit message.',
    'Return only the commit message text. Do not include a preamble, quotes, or code fences.',
    '',
    'Rules:',
    '- First line: imperative mood, <= 72 chars, no trailing period.',
    '- Optional body: blank line, then short wrapped bullet points or prose explaining WHY.',
    '- Capture the primary user-visible or developer-visible change.',
    `- Use only the ${context.source === 'staged' ? 'staged' : 'working tree'} changes below as context.`,
    '- Do not include "Co-authored-by" or other git trailers.',
    '',
    `Branch: ${context.branch ?? '(detached)'}`,
    '',
    `${context.source === 'staged' ? 'Staged' : 'Working tree'} files:`,
    context.summary || '(not available)',
    '',
    `${context.source === 'staged' ? 'Staged' : 'Working tree'} patch:`,
    '```diff',
    context.patch
      ? truncatePatch(context.patch, COMMIT_MESSAGE_PATCH_BUDGET)
      : '(diff omitted — too large to read; infer the change from the staged file list above)',
    '```',
  ].join('\n');
  const instructions = writingInstructions.trim();
  return instructions ? `${base}\n\nAdditional user prompt:\n${instructions}` : base;
}

/** Shares the prompt budget across files so one generated file cannot hide all other changes. */
function truncatePatch(patch: string, budget: number): string {
  if (Buffer.byteLength(patch, 'utf8') <= budget) return patch;
  const boundary = '\ndiff --git ';
  const sections: string[] = [];
  let start = 0;
  let next = patch.indexOf(boundary);
  while (next !== -1) {
    sections.push(patch.slice(start, next + 1));
    start = next + 1;
    next = patch.indexOf(boundary, start);
  }
  sections.push(patch.slice(start));
  const allocations = allocatePatchBudget(
    sections.map((section) => Buffer.byteLength(section, 'utf8')),
    budget,
  );
  return sections.map((section, index) => clipPatchSection(section, allocations[index]!)).join('');
}

function allocatePatchBudget(sizes: number[], budget: number): number[] {
  const allocations = sizes.map(() => 0);
  let active = sizes.map((_, index) => index);
  let remaining = budget;
  while (active.length > 0 && remaining > 0) {
    const share = Math.floor(remaining / active.length);
    if (share === 0) break;
    const next: number[] = [];
    for (const index of active) {
      const grant = Math.min(sizes[index]! - allocations[index]!, share);
      allocations[index]! += grant;
      remaining -= grant;
      if (allocations[index]! < sizes[index]!) next.push(index);
    }
    active = next;
  }
  return allocations;
}

const PATCH_TRUNCATION_MARKER = '\n...(diff truncated)\n';

function clipPatchSection(section: string, budget: number): string {
  if (Buffer.byteLength(section, 'utf8') <= budget) return section;
  const contentBudget = budget - Buffer.byteLength(PATCH_TRUNCATION_MARKER, 'utf8');
  if (contentBudget <= 0) return truncateUtf8(PATCH_TRUNCATION_MARKER, Math.max(0, budget));
  let prefix = truncateUtf8(section, contentBudget);
  const lineBreak = prefix.lastIndexOf('\n');
  if (lineBreak > prefix.length / 2) prefix = prefix.slice(0, lineBreak);
  return `${prefix}${PATCH_TRUNCATION_MARKER}`;
}

/** Removes common one-shot CLI framing and normalizes the Git subject. */
function normalizeMessage(value: string): string {
  let message = value.replace(/\r\n/g, '\n').trim();
  const firstNewline = message.indexOf('\n');
  if (firstNewline !== -1) {
    const firstLine = message.slice(0, firstNewline);
    if (/^(generating|thinking)\b/i.test(firstLine) || /^[.…]+$/.test(firstLine.trim()))
      message = message.slice(firstNewline + 1).trim();
  }
  const fenced = message.match(/^```[A-Za-z0-9_-]*\n([\s\S]*)\n```$/);
  if (fenced) message = fenced[1]!.trim();
  message = message.replace(/^(\s*)(?:[-*•●]\s+|\d+[.)]\s+)/, '$1').trim();
  if (!message)
    throw new HearthRuntimeError(
      'TEXT_GENERATION_INVALID',
      'The Provider returned an empty commit message.',
      true,
    );
  const newline = message.indexOf('\n');
  const rawSubject = newline === -1 ? message : message.slice(0, newline);
  const subject =
    rawSubject.trim().replace(/[.]+$/g, '').slice(0, 72).trimEnd() || 'Update project files';
  const body = newline === -1 ? '' : message.slice(newline + 1).trim();
  return body ? `${subject}\n\n${body}` : subject;
}
