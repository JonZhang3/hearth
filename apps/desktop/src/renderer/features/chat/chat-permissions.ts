import type { ProviderKind, RuntimeMode } from '@hearth/contracts';

const CODEX_OPTIONS = [
  {
    value: 'approval-required',
    labelKey: 'chat.permission.codex.ask',
    descriptionKey: 'chat.permission.codex.askDescription',
  },
  {
    value: 'auto-accept-edits',
    labelKey: 'chat.permission.codex.assist',
    descriptionKey: 'chat.permission.codex.assistDescription',
  },
  {
    value: 'full-access',
    labelKey: 'chat.permission.codex.full',
    descriptionKey: 'chat.permission.codex.fullDescription',
  },
] as const satisfies ReadonlyArray<{
  value: RuntimeMode;
  labelKey: string;
  descriptionKey: string;
}>;

const CLAUDE_OPTIONS = [
  {
    value: 'approval-required',
    labelKey: 'chat.permission.claude.default',
    descriptionKey: 'chat.permission.claude.defaultDescription',
  },
  {
    value: 'auto-accept-edits',
    labelKey: 'chat.permission.claude.acceptEdits',
    descriptionKey: 'chat.permission.claude.acceptEditsDescription',
  },
  {
    value: 'full-access',
    labelKey: 'chat.permission.claude.bypass',
    descriptionKey: 'chat.permission.claude.bypassDescription',
  },
] as const satisfies ReadonlyArray<{
  value: RuntimeMode;
  labelKey: string;
  descriptionKey: string;
}>;

const OPENCODE_OPTIONS = [
  {
    value: 'approval-required',
    labelKey: 'chat.permission.opencode.ask',
    descriptionKey: 'chat.permission.opencode.askDescription',
  },
  {
    value: 'auto-accept-edits',
    labelKey: 'chat.permission.opencode.autoEdit',
    descriptionKey: 'chat.permission.opencode.autoEditDescription',
  },
  {
    value: 'full-access',
    labelKey: 'chat.permission.opencode.full',
    descriptionKey: 'chat.permission.opencode.fullDescription',
  },
] as const satisfies ReadonlyArray<{
  value: RuntimeMode;
  labelKey: string;
  descriptionKey: string;
}>;

const PI_OPTIONS = [
  {
    value: 'approval-required',
    labelKey: 'chat.permission.pi.readOnly',
    descriptionKey: 'chat.permission.pi.readOnlyDescription',
  },
  {
    value: 'full-access',
    labelKey: 'chat.permission.pi.full',
    descriptionKey: 'chat.permission.pi.fullDescription',
  },
] as const satisfies ReadonlyArray<{
  value: RuntimeMode;
  labelKey: string;
  descriptionKey: string;
}>;

export type ChatPermissionOption =
  | (typeof CODEX_OPTIONS)[number]
  | (typeof CLAUDE_OPTIONS)[number]
  | (typeof OPENCODE_OPTIONS)[number]
  | (typeof PI_OPTIONS)[number];

/** Returns only permission modes with distinct behavior for the selected Provider. */
export function chatPermissionOptions(kind: ProviderKind): readonly ChatPermissionOption[] {
  if (kind === 'claude') return CLAUDE_OPTIONS;
  if (kind === 'opencode') return OPENCODE_OPTIONS;
  if (kind === 'pi') return PI_OPTIONS;
  return CODEX_OPTIONS;
}

/** Normalizes persisted generic modes to a mode supported by the selected Provider. */
export function normalizeChatRuntimeMode(kind: ProviderKind, mode: RuntimeMode): RuntimeMode {
  return kind === 'pi' && mode === 'auto-accept-edits' ? 'full-access' : mode;
}
