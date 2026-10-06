import type {
  ChatInteraction,
  ProviderKind,
  TerminalAgentActivity,
  TerminalAgentKind,
  TerminalAgentState,
  WorkspaceAgentSummary,
} from '@hearth/contracts';
import type { TFunction } from 'i18next';

const NOTIFICATION_BODY_MAX_CHARACTERS = 180;
const NOTIFICATION_CONTEXT_MAX_CHARACTERS = 80;
const NOTIFICATION_TITLE_MAX_CHARACTERS = 128;

type ChatAgentSummary = Extract<WorkspaceAgentSummary, { kind: 'chat' }>;

/** Revalidates delayed notifications and uses current metadata for a still-active status. */
export async function resolveChatAgentNotificationSummary(
  observed: ChatAgentSummary,
  ready: Promise<void>,
  readCurrent: () => WorkspaceAgentSummary | undefined,
): Promise<ChatAgentSummary | undefined> {
  await ready;
  const current = readCurrent();
  if (
    current?.kind !== 'chat' ||
    current.threadId !== observed.threadId ||
    current.workspaceId !== observed.workspaceId ||
    current.activity !== observed.activity ||
    current.sequence < observed.sequence
  )
    return undefined;
  return current;
}

export interface AgentNotificationLabels {
  assistant: string;
  workspace: string;
  actions: Record<'done' | 'waiting-input' | 'waiting-permission', string>;
  conversation: (title: string) => string;
  fallbacks: Record<'done' | 'waiting-input' | 'waiting-permission', string>;
}

/** Reads notification copy from the caller's current application locale. */
export function createAgentNotificationLabels(t: TFunction): AgentNotificationLabels {
  return {
    assistant: t('notifications.agent.assistant'),
    workspace: t('notifications.agent.workspace'),
    actions: {
      done: t('agentNotification.actions.done'),
      'waiting-input': t('agentNotification.actions.question'),
      'waiting-permission': t('agentNotification.actions.permission'),
    },
    conversation: (title) => t('agentNotification.conversation', { title }),
    fallbacks: {
      done: t('notifications.agent.done'),
      'waiting-input': t('notifications.agent.question'),
      'waiting-permission': t('notifications.agent.permission'),
    },
  };
}

/** Uses concrete Provider content without leaking Runtime's English activity titles. */
export function chatNotificationInteractionMessage(
  interaction: ChatInteraction | undefined,
): string | undefined {
  return (
    interaction?.description?.trim() ||
    interaction?.questions
      ?.map((question) => question.title.trim())
      .filter((title) => title && title !== 'Response')
      .join('\n') ||
    undefined
  );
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
    [input.projectName, input.workspaceName].filter(Boolean).join(' / ') || input.labels.workspace,
    NOTIFICATION_CONTEXT_MAX_CHARACTERS,
  );
  const provider = providerLabel(input.agent.kind, input.labels.assistant);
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
    [
      bodyCandidate,
      ...(input.agent.activity === 'done'
        ? [conversationFallback, input.labels.fallbacks[input.agent.activity]]
        : [input.labels.fallbacks[input.agent.activity], conversationFallback]),
    ]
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
    [input.projectName, input.workspaceName].filter(Boolean).join(' / ') || input.labels.workspace,
    NOTIFICATION_CONTEXT_MAX_CHARACTERS,
  );
  const provider = providerLabel(input.providerKind, input.labels.assistant);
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
    [
      bodyCandidate,
      ...(input.activity === 'done'
        ? [conversationFallback, input.labels.fallbacks[input.activity]]
        : [input.labels.fallbacks[input.activity], conversationFallback]),
    ]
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
  fallback = 'Workspace',
): string {
  if (branch?.trim()) return branch.trim();
  return (
    workspacePath
      .replace(/[\\/]+$/gu, '')
      .split(/[\\/]/gu)
      .at(-1) || fallback
  );
}

function isNotifiableActivity(
  activity: TerminalAgentActivity,
): activity is 'done' | 'waiting-input' | 'waiting-permission' {
  return activity === 'done' || activity === 'waiting-input' || activity === 'waiting-permission';
}

function providerLabel(kind: TerminalAgentKind | ProviderKind | null, fallback: string): string {
  if (kind === 'claude') return 'Claude Code';
  if (kind === 'opencode') return 'OpenCode';
  if (kind === 'pi') return 'Pi';
  if (kind === 'codex') return 'Codex';
  return fallback;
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
