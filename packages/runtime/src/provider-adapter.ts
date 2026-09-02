import type {
  ProviderCapabilities,
  ProviderInstanceConfig,
  ProviderKind,
  ProviderModel,
  ProviderRuntimeEvent,
  ProviderSession,
  ProviderSnapshot,
  SendTurnInput,
  StartSessionInput,
  ThreadId,
  TurnId,
  TurnStartResult,
} from '@hearth/contracts';

export interface RecoverSessionInput {
  readonly session: ProviderSession;
}

export interface InterruptTurnInput {
  readonly threadId: ThreadId;
  readonly turnId?: TurnId;
}

export interface ProviderAdapter {
  readonly kind: ProviderKind;
  readonly config: ProviderInstanceConfig;
  readonly capabilities: ProviderCapabilities;
  readonly events: AsyncIterable<ProviderRuntimeEvent>;
  probe(signal: AbortSignal): Promise<ProviderSnapshot>;
  listModels(signal: AbortSignal): Promise<ReadonlyArray<ProviderModel>>;
  startSession(input: StartSessionInput & { readonly threadId: ThreadId }): Promise<ProviderSession>;
  recoverSession(input: RecoverSessionInput): Promise<ProviderSession>;
  sendTurn(input: SendTurnInput): Promise<TurnStartResult>;
  interruptTurn(input: InterruptTurnInput): Promise<void>;
  stopSession(threadId: ThreadId): Promise<void>;
  dispose(): Promise<void>;
}
