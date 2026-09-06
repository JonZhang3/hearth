import type { ModelSelection, ProviderKind, ProviderModel, ProviderResumeCursor, ProviderRuntimeEvent, ProviderSessionStatus, RuntimeMode, ThreadId, TurnId } from '@hearth/contracts';

export const REASONING_EFFORT_OPTION_ID = 'reasoningEffort';

/** Returns the explicitly selected reasoning effort when the option is a string. */
export function getReasoningEffort(selection: ModelSelection | null | undefined): string | undefined {
  const value = selection?.options?.[REASONING_EFFORT_OPTION_ID];
  return typeof value === 'string' ? value : undefined;
}

/** Resolves a requested effort against the selected model's current catalog metadata. */
export function resolveReasoningEffort(model: ProviderModel, requested?: string): string | undefined {
  if (requested && model.reasoningEfforts.includes(requested)) return requested;
  if (model.defaultReasoningEffort && model.reasoningEfforts.includes(model.defaultReasoningEffort)) {
    return model.defaultReasoningEffort;
  }
  return model.reasoningEfforts[0];
}

/** Normalizes one selection without carrying an unsupported effort into Provider execution. */
export function normalizeModelSelection(selection: ModelSelection, model: ProviderModel): ModelSelection {
  const options = { ...(selection.options ?? {}) };
  delete options[REASONING_EFFORT_OPTION_ID];
  const effort = resolveReasoningEffort(model, getReasoningEffort(selection));
  if (effort) options[REASONING_EFFORT_OPTION_ID] = effort;
  return {
    instanceId: selection.instanceId,
    model: selection.model,
    ...(Object.keys(options).length > 0 ? { options } : {}),
  };
}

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
