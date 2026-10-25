import type { ChatPlugins } from './chat-plugins.ts';
import type {
  ModelSelection,
  ChatActivity,
  ProviderCapabilities,
  ProviderInstanceConfig,
  ProviderKind,
  ProviderSkillScope,
  ProviderRuntimeEvent,
  ProviderSession,
  ProviderSnapshot,
  ChatResource,
  ChatSessionAccessResult,
  SendTurnInput,
  StartSessionInput,
  ThreadId,
  TurnId,
  TurnStartResult,
  ProviderResumeCursor,
} from '@hearth/contracts';

/** Runtime-only Skill metadata. Native paths are removed before Renderer transport. */
export interface ProviderDiscoveredSkill {
  name: string;
  description: string;
  scope: ProviderSkillScope;
  path?: string;
  sourceName?: string;
  enabled: boolean;
  /** Provider-native invocation. Omitted for file-backed Skills. */
  invocation?: string;
  aliases?: string[];
  execution?: 'file' | 'native';
}

/** Defines the discovery context while adapters keep Provider-specific loading rules private. */
export interface ProviderSkillDiscoveryInput {
  cwd: string;
  includeProject: boolean;
  forceReload: boolean;
}

export interface NativeHistorySession {
  nativeSessionId: string;
  title: string;
  createdAt: string;
  updatedAt: string;
  messageCount?: number;
  modelId?: string;
  locator?: string;
}

export interface NativeHistoryMessage {
  key: string;
  /** Native Turn identity used to keep imported transcript boundaries stable. */
  nativeTurnId?: string;
  /** Stable native references shared with live Provider events when available. */
  providerRefs?: Record<string, string>;
  /** Shared position in the Provider transcript across messages and activities. */
  sourceOrdinal: number;
  role: 'user' | 'assistant';
  /** Distinguishes Runtime or Provider-injected context from an actual user prompt. */
  source?: 'user' | 'agent-notification';
  stream?: 'assistant' | 'reasoning';
  /** Identifies a Provider-native final plan so history uses the same Message semantics as live events. */
  proposedPlan?: boolean;
  content: string;
  createdAt: string;
  /** Preserves the native completion boundary when it differs from creation. */
  updatedAt?: string;
  images?: Array<{ name: string; data: string }>;
  /** Native local image references, resolved into owned storage only by Runtime. */
  localImages?: Array<{ name: string; path: string }>;
}

export interface NativeHistoryActivity {
  key: string;
  /** Native Turn identity used to keep imported transcript boundaries stable. */
  nativeTurnId?: string;
  /** Stable native references shared with live Provider events when available. */
  providerRefs?: Record<string, string>;
  /** Shared position in the Provider transcript across messages and activities. */
  sourceOrdinal: number;
  kind: 'tool' | 'plan' | 'diff' | 'compaction' | 'status' | 'warning' | 'error';
  title: string;
  detail?: string;
  status: 'done' | 'failed' | 'resolved';
  /** Structured Provider task progress, distinct from a final proposed Plan document. */
  steps?: ChatActivity['steps'];
  toolCallId?: string;
  createdAt: string;
  payload?: Record<string, unknown>;
}

export interface NativeHistoryTranscript {
  session: NativeHistorySession;
  resumeCursor: ProviderResumeCursor;
  messages: NativeHistoryMessage[];
  activities: NativeHistoryActivity[];
}

export interface RecoverSessionInput {
  readonly session: ProviderSession;
}

export interface InterruptTurnInput {
  readonly threadId: ThreadId;
  readonly turnId?: TurnId;
}

export interface CompactSessionInput {
  readonly threadId: ThreadId;
}

/** A resolved native boundary; adapters must not mutate the source context. */
export interface ForkContextInput {
  threadId: ThreadId;
  targetThreadId: ThreadId;
  beforeTurnId?: string;
  lastTurnId?: string;
  inclusiveMessageId?: string;
  exclusiveMessageId?: string;
  entryId?: string;
  position?: 'before' | 'at';
}

/** Isolated text-only request; implementations must not publish Chat events. */
export interface TitleGenerationInput {
  selection: ModelSelection;
  cwd: string;
  prompt: string;
  signal: AbortSignal;
}

export interface ProviderAdapter {
  /** Unknown adapters retain a short grace period for native title events. */
  readonly nativeTitleGeneration?: 'automatic' | 'none';
  generateTitle?(input: TitleGenerationInput): Promise<string>;

  /** Reads only a native display title without acquiring a conversation writer. */
  readSessionTitle?(session: ProviderSession): Promise<string | undefined>;
  /** Updates native metadata without prompting or resuming the conversation. */
  renameSession?(session: ProviderSession, title: string): Promise<void>;
  /** Metadata-only lookup for a Terminal binding without a Hearth Chat thread. */
  readNativeTitle?(sessionId: string, cwd: string): Promise<string | undefined>;
  chatPlugins?: ChatPlugins;
  forkContext?(input: ForkContextInput): Promise<ProviderSession>;
  /** Lists lightweight, current-directory native sessions without loading transcript bodies. */
  listHistory?(cwd: string): Promise<NativeHistorySession[]>;
  /** Reads and normalizes one selected native transcript for durable import. */
  readHistory?(session: NativeHistorySession, cwd: string): Promise<NativeHistoryTranscript>;
  readonly kind: ProviderKind;
  readonly config: ProviderInstanceConfig;
  readonly capabilities: ProviderCapabilities;
  readonly events: AsyncIterable<ProviderRuntimeEvent>;
  /** Native catalogs execute invocations directly instead of injecting file Markdown. */
  readonly skillCatalogMode?: 'file' | 'native';
  /** Reports whether this adapter currently owns the Thread's live runtime. */
  hasSession(threadId: ThreadId): boolean;
  /** Whether a resident session can be reused; cleanup-only sessions must be recovered. */
  isSessionReady?(threadId: ThreadId): boolean;
  /** Checks native ownership without starting or resuming the conversation. */
  inspectSessionAccess?(session: ProviderSession): Promise<ChatSessionAccessResult>;
  /** Discovers Composer resources without acquiring a conversation writer. */
  discoverResources?(cwd: string, signal: AbortSignal): Promise<ChatResource[]>;
  /** Discovers Skills for one explicit catalog context without acquiring a conversation writer. */
  discoverSkills?(
    signal: AbortSignal,
    input: ProviderSkillDiscoveryInput,
  ): Promise<ProviderDiscoveredSkill[]>;
  /** Reports raw, per-server MCP connection status for a running session, when supported (see `capabilities.features` 'mcp.status'). */
  mcpStatus?(threadId: ThreadId): Promise<unknown>;
  probe(signal: AbortSignal): Promise<ProviderSnapshot>;
  startSession(
    input: StartSessionInput & { readonly threadId: ThreadId; title?: string },
  ): Promise<ProviderSession>;
  recoverSession(input: RecoverSessionInput): Promise<ProviderSession>;
  sendTurn(input: SendTurnInput): Promise<TurnStartResult>;
  interruptTurn(input: InterruptTurnInput): Promise<void>;
  /** Compacts the active context and resolves only after the Provider reaches a terminal state. */
  compact?(input: CompactSessionInput): Promise<void>;
  /** Cancels a running manual context compaction. */
  cancelCompaction?(threadId: ThreadId): Promise<void>;
  /** Updates native archive state without creating or resuming a conversation. */
  setSessionArchived?(session: ProviderSession, archived: boolean): Promise<void>;
  stopSession(threadId: ThreadId): Promise<void>;
  dispose(): Promise<void>;
}
