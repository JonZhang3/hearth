import type { ProviderKind, RuntimeMode } from '@hearth/contracts';

const OPTIONS = {
  'codex-default': {
    value: 'codex-default',
    labelKey: 'chat.permission.codex.default',
    descriptionKey: 'chat.permission.codex.defaultDescription',
  },
  'codex-auto-review': {
    value: 'codex-auto-review',
    labelKey: 'chat.permission.codex.autoReview',
    descriptionKey: 'chat.permission.codex.autoReviewDescription',
  },
  'codex-full-access': {
    value: 'codex-full-access',
    labelKey: 'chat.permission.codex.full',
    descriptionKey: 'chat.permission.codex.fullDescription',
  },
  'claude-default': {
    value: 'claude-default',
    labelKey: 'chat.permission.claude.default',
    descriptionKey: 'chat.permission.claude.defaultDescription',
  },
  'claude-accept-edits': {
    value: 'claude-accept-edits',
    labelKey: 'chat.permission.claude.acceptEdits',
    descriptionKey: 'chat.permission.claude.acceptEditsDescription',
  },
  'claude-auto': {
    value: 'claude-auto',
    labelKey: 'chat.permission.claude.auto',
    descriptionKey: 'chat.permission.claude.autoDescription',
  },
  'claude-bypass': {
    value: 'claude-bypass',
    labelKey: 'chat.permission.claude.bypass',
    descriptionKey: 'chat.permission.claude.bypassDescription',
  },
} as const satisfies Partial<
  Record<RuntimeMode, { value: RuntimeMode; labelKey: string; descriptionKey: string }>
>;

export type ChatPermissionOption = (typeof OPTIONS)[keyof typeof OPTIONS];

/** Returns only permission modes reported by the selected Provider instance. */
export function chatPermissionOptions(
  kind: ProviderKind,
  runtimeModes: readonly RuntimeMode[] | undefined,
): readonly ChatPermissionOption[] {
  if (kind !== 'codex' && kind !== 'claude') return [];
  return (runtimeModes ?? []).flatMap((mode) => {
    const option = OPTIONS[mode as keyof typeof OPTIONS];
    return option ? [option] : [];
  });
}

/** Keeps a supported selection or falls back to the Provider's declared default. */
export function normalizeChatRuntimeMode(
  mode: RuntimeMode,
  runtimeModes: readonly RuntimeMode[] | undefined,
  defaultMode: RuntimeMode | undefined,
): RuntimeMode {
  if (runtimeModes?.includes(mode)) return mode;
  return defaultMode ?? runtimeModes?.[0] ?? 'provider-default';
}
