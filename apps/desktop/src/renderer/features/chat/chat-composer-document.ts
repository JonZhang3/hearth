import type { ChatContext, ChatDraftDocument } from '@hearth/contracts';

export type InlineRange = NonNullable<ChatDraftDocument['inlineReferences']>['ranges'][number];
export interface ComposerTrigger {
  marker: string;
  query: string;
  start: number;
  end: number;
  /** Button-opened menus use the current caret instead of replacing text in the draft. */
  source?: 'button';
}

export interface ComposerSkillExecution {
  kind: 'file' | 'native';
  invocation: string;
}

/** Converts one catalog Skill into draft text and optional native dispatch metadata. */
export function composerSkillInsertion(execution: ComposerSkillExecution): {
  text: string;
  nativeCommand?: string;
} {
  const invocation = execution.invocation.replace(/^\/+/, '');
  return {
    text: `/${invocation} `,
    ...(execution.kind === 'native' ? { nativeCommand: invocation } : {}),
  };
}

/** Resolves focus-driven trigger updates without reopening a deliberately dismissed menu. */
export function reconcileComposerTrigger(
  previous: ComposerTrigger | null,
  next: ComposerTrigger | null,
  dismissedSignature: string | null,
): ComposerTrigger | null {
  if (previous?.source === 'button' && !next) return previous;
  const signature = JSON.stringify(next);
  if (JSON.stringify(previous) === signature) return previous;
  return dismissedSignature === signature ? null : next;
}

/** Finds a trigger at a collapsed cursor without treating existing references as editable text. */
export function detectComposerTrigger(
  text: string,
  cursor: number,
  ranges: InlineRange[],
): ComposerTrigger | null {
  if (ranges.some(({ start, end }) => cursor > start && cursor <= end)) return null;
  const prefix = text.slice(0, cursor);
  const match = /(?:^|\s)([@/])([^\s]*)$/.exec(prefix);
  if (!match) return null;
  return { marker: match[1]!, query: match[2]!, start: cursor - match[2]!.length - 1, end: cursor };
}

/** Rejects stale or ambiguous positions rather than converting ordinary text into references. */
export function resolveInlineRanges(text: string, document?: ChatDraftDocument): InlineRange[] {
  if (!document) return [];
  const contexts = new Map(document.contexts.map((context) => [context.id, context]));
  const candidates =
    document.inlineReferences?.ranges ??
    document.contexts.flatMap((context) => {
      if (context.browserAnnotation) return [];
      const token = `@${context.label}`;
      const start = text.indexOf(token);
      if (
        start < 0 ||
        text.indexOf(token, start + 1) >= 0 ||
        document.contexts.filter(({ label }) => label === context.label).length !== 1
      )
        return [];
      const end = start + token.length;
      if ((start && !/\s/.test(text[start - 1]!)) || (end < text.length && !/\s/.test(text[end]!)))
        return [];
      return [{ contextId: context.id, start, end }];
    });
  let previousEnd = 0;
  return [...candidates]
    .sort((a, b) => a.start - b.start)
    .filter((range) => {
      const context = contexts.get(range.contextId);
      if (
        !context ||
        range.start < previousEnd ||
        range.end > text.length ||
        range.end <= range.start ||
        text.slice(range.start, range.end) !== referenceText(context)
      )
        return false;
      previousEnd = range.end;
      return true;
    });
}

/** Keeps the transport text independent from the shorter visual reference label. */
export function referenceText(context: ChatContext): string {
  return `@${context.label}`;
}

/** Accepts only persisted Skill spans that still match the submitted text. */
export function resolveInlineSkills(text: string, document?: ChatDraftDocument) {
  const references = resolveInlineRanges(text, document);
  let previousEnd = 0;
  return [...(document?.inlineSkills ?? [])]
    .sort((a, b) => a.start - b.start)
    .filter((range) => {
      if (
        range.start < previousEnd ||
        range.start < 0 ||
        range.end > text.length ||
        range.end <= range.start ||
        text.slice(range.start, range.end) !== `/${range.invocation}` ||
        references.some((reference) => range.start < reference.end && range.end > reference.start)
      )
        return false;
      previousEnd = range.end;
      return true;
    });
}

/** Rebases semantic spans when submission trims the draft's leading whitespace. */
export function submittedComposerDocument(
  text: string,
  document?: ChatDraftDocument,
): ChatDraftDocument | undefined {
  if (!document) return undefined;
  const offset = text.length - text.trimStart().length;
  if (!offset) return document;
  return {
    ...document,
    ...(document.inlineReferences
      ? {
          inlineReferences: {
            version: 1,
            ranges: resolveInlineRanges(text, document).map((range) => ({
              ...range,
              start: range.start - offset,
              end: range.end - offset,
            })),
          },
        }
      : {}),
    ...(document.inlineSkills
      ? {
          inlineSkills: resolveInlineSkills(text, document).map((range) => ({
            ...range,
            start: range.start - offset,
            end: range.end - offset,
          })),
        }
      : {}),
  };
}
