import type { ModelSelection, ProviderKind, ProviderResumeCursor, ProviderRuntimeEvent, ProviderSessionStatus, RuntimeMode, ThreadId, TurnId } from '@hearth/contracts';

export interface ThreadState {
  readonly id: ThreadId;
  readonly providerInstanceId: string;
  readonly provider: ProviderKind;
  readonly cwd: string;
  readonly runtimeMode: RuntimeMode;
  readonly modelSelection?: ModelSelection;
  readonly status: ProviderSessionStatus;
  readonly resumeCursor?: ProviderResumeCursor;
  readonly activeTurnId?: TurnId;
  readonly lastError?: string;
  readonly lastEventSequence: number;
  readonly createdAt: string;
  readonly updatedAt: string;
}

export interface TurnState {
  readonly id: TurnId;
  readonly threadId: ThreadId;
  readonly status: 'running' | 'completed' | 'interrupted' | 'failed';
  readonly createdAt: string;
  readonly updatedAt: string;
}

export interface ThreadProjection {
  readonly thread: ThreadState;
  readonly turns: ReadonlyArray<TurnState>;
  readonly events: ReadonlyArray<{ readonly sequence: number; readonly event: ProviderRuntimeEvent }>;
}
