import type {
  ProviderKind,
  TerminalAgentActivity,
  TerminalAgentKind,
  TerminalAgentState,
} from '@hearth/contracts';

const NOTIFICATION_BODY_MAX_CHARACTERS = 180;
const NOTIFICATION_CONTEXT_MAX_CHARACTERS = 80;
const NOTIFICATION_TITLE_MAX_CHARACTERS = 128;

export interface AgentNotificationLabels {
  actions: Record<'done' | 'waiting-input' | 'waiting-permission', string>;
  conversation: (title: string) => string;
  fallbacks: Record<'done' | 'waiting-input' | 'waiting-permission', string>;
}

/** Gives every observed Agent transition a stable native-notification identity. */
export function buildAgentNotificationId(
  sessionId: string,
  generation: number,
  statusSequence: number,
  activity: 'done' | 'waiting-input' | 'waiting-permission',
): string {
  return `${sessionId}:${generation}:${statusSequence}:${activity}`;
}

/** Formats one Provider status transition into bounded native-notification copy. */
export function buildAgentNotification(input: {
  agent: TerminalAgentState;
  projectName?: string;
  workspaceName?: string;
  labels: AgentNotificationLabels;
}): { title: string; body: string } | undefined {
  if (!isNotifiableActivity(input.agent.activity)) return undefined;
  const context = normalizeText(
    [input.projectName, input.workspaceName].filter(Boolean).join(' / ') || 'Workspace',
    NOTIFICATION_CONTEXT_MAX_CHARACTERS,
  );
  const provider = providerLabel(input.agent.kind);
  const action = input.labels.actions[input.agent.activity];
  const title = normalizeText(
    `${context} - ${provider} ${action}`,
    NOTIFICATION_TITLE_MAX_CHARACTERS,
  );
  const bodyCandidate =
    input.agent.activity === 'done'
      ? input.agent.lastAssistantMessage
      : input.agent.activity === 'waiting-input'
        ? (input.agent.interactionMessage ?? input.agent.lastAssistantMessage)
        : (input.agent.interactionMessage ??
          formatToolPreview(input.agent.toolName, input.agent.toolInput));
  const conversationFallback = input.agent.chatTitle
    ? input.labels.conversation(input.agent.chatTitle)
    : undefined;
  const body =
    [bodyCandidate, conversationFallback, input.labels.fallbacks[input.agent.activity]]
      .map((candidate) =>
        candidate ? normalizeText(candidate, NOTIFICATION_BODY_MAX_CHARACTERS) : '',
      )
      .find(Boolean) ?? '';
  return { title, body };
}

/** Gives every observed Chat Thread transition a stable native-notification identity. */
export function buildChatAgentNotificationId(
  threadId: string,
  sequence: number,
  activity: 'done' | 'waiting-input' | 'waiting-permission',
): string {
  return `chat:${threadId}:${sequence}:${activity}`;
}

/** Formats one Chat Thread status transition into bounded native-notification copy. */
export function buildChatAgentNotification(input: {
  activity: 'done' | 'waiting-input' | 'waiting-permission';
  providerKind: ProviderKind | null;
  chatTitle: string;
  projectName?: string;
  workspaceName?: string;
  lastAssistantMessage?: string;
  interactionMessage?: string;
  labels: AgentNotificationLabels;
}): { title: string; body: string } {
  const context = normalizeText(
    [input.projectName, input.workspaceName].filter(Boolean).join(' / ') || 'Workspace',
    NOTIFICATION_CONTEXT_MAX_CHARACTERS,
  );
  const provider = providerLabel(input.providerKind);
  const action = input.labels.actions[input.activity];
  const title = normalizeText(
    `${context} - ${provider} ${action}`,
    NOTIFICATION_TITLE_MAX_CHARACTERS,
  );
  const bodyCandidate =
    input.activity === 'done' ? input.lastAssistantMessage : input.interactionMessage;
  const conversationFallback = input.chatTitle
    ? input.labels.conversation(input.chatTitle)
    : undefined;
  const body =
    [bodyCandidate, conversationFallback, input.labels.fallbacks[input.activity]]
      .map((candidate) =>
        candidate ? normalizeText(candidate, NOTIFICATION_BODY_MAX_CHARACTERS) : '',
      )
      .find(Boolean) ?? '';
  return { title, body };
}

/** Uses the Workspace branch when available and falls back to the directory name. */
export function resolveNotificationWorkspaceName(
  branch: string | null,
  workspacePath: string,
): string {
  if (branch?.trim()) return branch.trim();
  return (
    workspacePath
      .replace(/[\\/]+$/gu, '')
      .split(/[\\/]/gu)
      .at(-1) || 'Workspace'
  );
}

function isNotifiableActivity(
  activity: TerminalAgentActivity,
): activity is 'done' | 'waiting-input' | 'waiting-permission' {
  return activity === 'done' || activity === 'waiting-input' || activity === 'waiting-permission';
}

function providerLabel(kind: TerminalAgentKind | ProviderKind | null): string {
  if (kind === 'claude') return 'Claude Code';
  if (kind === 'opencode') return 'OpenCode';
  if (kind === 'pi') return 'Pi';
  if (kind === 'codex') return 'Codex';
  return 'Assistant';
}

function formatToolPreview(
  toolName: string | undefined,
  toolInput: string | undefined,
): string | undefined {
  if (toolName && toolInput) return `${toolName}: ${toolInput}`;
  return toolName ?? toolInput;
}

/** Removes terminal controls and common Markdown decoration before Unicode-safe truncation. */
function normalizeText(value: string, maxCharacters: number): string {
  const normalized = value
    .replace(/\u001b\[[0-?]*[ -/]*[@-~]/gu, '')
    .replace(/```/gu, '')
    .replace(/`([^`]+)`/gu, '$1')
    .replace(/!?(?:\[([^\]]+)\])\([^\s)]+\)/gu, '$1')
    .replace(/(^|\n)\s{0,3}(?:#{1,6}|>|[-+*])\s+/gu, '$1')
    .replace(/[\u0000-\u001f\u007f]/gu, ' ')
    .replace(/\s+/gu, ' ')
    .trim();
  const characters = Array.from(normalized);
  return characters.length <= maxCharacters
    ? normalized
    : `${characters.slice(0, Math.max(0, maxCharacters - 1)).join('')}…`;
}
