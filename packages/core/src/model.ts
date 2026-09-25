import type {
  ModelSelection,
  ProviderKind,
  ProviderModel,
  ProviderResumeCursor,
  ProviderRuntimeEvent,
  ProviderSessionStatus,
  RuntimeMode,
  ThreadId,
  TurnId,
} from '@hearth/contracts';

export const REASONING_EFFORT_OPTION_ID = 'reasoningEffort';
export const FAST_MODE_OPTION_ID = 'fastMode';
export const REASONING_AUTO_OPTION_ID = 'reasoningAuto';
export const MODEL_VARIANT_OPTION_ID = 'variant';
/** The synthetic "no extended thinking" effort value. Real for Pi (passed straight through to its
 * SDK); synthesized for Claude, whose adapter translates it into `thinking:{type:'disabled'}`
 * instead of sending it as an `effort` value. A shared constant keeps every reader/writer of this
 * sentinel — the Pi and Claude adapters, and the composer's `emptyValue` UI prop — in lockstep. */
export const REASONING_EFFORT_OFF = 'off';

/** Returns the explicitly selected reasoning effort when the option is a string. */
export function getReasoningEffort(
  selection: ModelSelection | null | undefined,
): string | undefined {
  const value = selection?.options?.[REASONING_EFFORT_OPTION_ID];
  return typeof value === 'string' ? value : undefined;
}

/** Resolves a requested effort against the selected model's current catalog metadata. */
export function resolveReasoningEffort(
  model: ProviderModel,
  requested?: string,
): string | undefined {
  if (requested && model.reasoningEfforts.includes(requested)) return requested;
  if (
    model.defaultReasoningEffort &&
    model.reasoningEfforts.includes(model.defaultReasoningEffort)
  ) {
    return model.defaultReasoningEffort;
  }
  return model.reasoningEfforts[0];
}

/** Returns the selected fast-mode service tier when the option is a string. */
export function getFastMode(selection: ModelSelection | null | undefined): string | undefined {
  const value = selection?.options?.[FAST_MODE_OPTION_ID];
  return typeof value === 'string' ? value : undefined;
}

/** Unlike reasoning effort, an unsupported or stale request resolves to "off" rather than a default tier. */
export function resolveFastModeTier(model: ProviderModel, requested?: string): string | undefined {
  if (requested && model.serviceTiers.includes(requested)) return requested;
  // Older Codex selections stored the UI label instead of the native priority tier ID.
  if (requested === 'fast' && model.serviceTiers.includes('priority')) return 'priority';
  return undefined;
}

/** Returns whether adaptive ("Auto") reasoning is explicitly enabled for this selection. */
export function getReasoningAuto(selection: ModelSelection | null | undefined): boolean {
  return selection?.options?.[REASONING_AUTO_OPTION_ID] === true;
}

export function getModelVariant(selection: ModelSelection | null | undefined): string | undefined {
  const value = selection?.options?.[MODEL_VARIANT_OPTION_ID];
  return typeof value === 'string' ? value : undefined;
}

/** Whether a model exposes a reasoning-effort control, independent of Provider kind. */
export function modelHasReasoningEffort(model: ProviderModel | undefined): boolean {
  return Boolean(model && model.reasoningEfforts.length > 0);
}

/** Whether a model exposes a fast-mode service tier, independent of Provider kind. */
export function modelHasFastMode(model: ProviderModel | undefined): boolean {
  return Boolean(model && model.serviceTiers.length > 0);
}

/** Flips the fast-mode service tier on or off for a selection — shared by every fast-mode toggle
 * control (the composer's `/fastMode` item and ProviderModelEffortPicker's Zap button). */
export function toggleFastModeSelection(
  selection: ModelSelection,
  model: ProviderModel,
): ModelSelection {
  const options = { ...(selection.options ?? {}) };
  if (getFastMode(selection)) delete options[FAST_MODE_OPTION_ID];
  else options[FAST_MODE_OPTION_ID] = model.serviceTiers[0]!;
  return normalizeModelSelection({ ...selection, options }, model);
}

/** Replaces one option with its resolved value, or drops it entirely when resolution comes up empty. */
function setOrDelete(
  options: Record<string, string | number | boolean>,
  id: string,
  resolved: string | boolean | undefined,
): void {
  delete options[id];
  if (resolved) options[id] = resolved;
}

/** Normalizes one selection without carrying an unsupported effort, fast-mode tier, or auto flag into Provider execution. */
export function normalizeModelSelection(
  selection: ModelSelection,
  model: ProviderModel,
): ModelSelection {
  const options = { ...(selection.options ?? {}) };
  setOrDelete(
    options,
    REASONING_EFFORT_OPTION_ID,
    resolveReasoningEffort(model, getReasoningEffort(selection)),
  );
  setOrDelete(options, FAST_MODE_OPTION_ID, resolveFastModeTier(model, getFastMode(selection)));
  setOrDelete(
    options,
    REASONING_AUTO_OPTION_ID,
    getReasoningAuto(selection) && model.supportsAutoReasoning,
  );
  const variant = getModelVariant(selection);
  setOrDelete(
    options,
    MODEL_VARIANT_OPTION_ID,
    variant && model.variantOptions?.includes(variant) ? variant : undefined,
  );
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
  readonly events: ReadonlyArray<{
    readonly sequence: number;
    readonly event: ProviderRuntimeEvent;
  }>;
}
