import {
  ChatTurnConfigurationSchema,
  ProviderInstanceIdSchema,
  type ChatTurnConfiguration,
  type ProviderInstanceId,
  type ModelSelection,
  type ProviderSettingsEntry,
} from '@hearth/contracts';
import { normalizeModelSelection } from '@hearth/core';
import { normalizeChatRuntimeMode } from './chat-permissions';

const STORAGE_KEY = 'hearth-chat-selection-preferences';
const PreferenceSchema = ChatTurnConfigurationSchema.pick({
  modelId: true,
  modelOptions: true,
  runtimeMode: true,
  autoAcceptPermissions: true,
});
type Preference = Pick<
  ChatTurnConfiguration,
  'modelId' | 'modelOptions' | 'runtimeMode' | 'autoAcceptPermissions'
>;
interface Preferences {
  version: 1;
  lastProviderInstanceId?: ProviderInstanceId;
  providers: Record<string, Preference>;
}
let nextSequence = 0;
let lastSuccessfulSequence = 0;
const providerSequences = new Map<string, number>();

/** Assigns intent order before asynchronous configuration writes start. */
export function beginChatSelection(): number {
  return ++nextSequence;
}

/** Reads defensively without making storage availability a prerequisite for Chat. */
function readPreferences(): Preferences {
  try {
    const value = JSON.parse(window.localStorage.getItem(STORAGE_KEY) ?? 'null');
    if (
      value?.version !== 1 ||
      !value.providers ||
      typeof value.providers !== 'object' ||
      Array.isArray(value.providers)
    )
      return { version: 1, providers: {} };
    return {
      version: 1,
      lastProviderInstanceId: ProviderInstanceIdSchema.optional().parse(
        value.lastProviderInstanceId,
      ),
      providers: Object.fromEntries(
        Object.entries(value.providers).flatMap(([id, entry]) => {
          const result = PreferenceSchema.safeParse(entry);
          return result.success ? [[id, result.data]] : [];
        }),
      ),
    };
  } catch {
    return { version: 1, providers: {} };
  }
}

/** Remembers only successful explicit selections; delayed replies cannot replace newer intent. */
export function rememberChatSelection(
  thread: Preference & { providerInstanceId: ProviderInstanceId | null },
  sequence: number,
): void {
  if (!thread.providerInstanceId || !thread.modelId) return;
  const id = thread.providerInstanceId;
  if (sequence < (providerSequences.get(id) ?? 0)) return;
  const preferences = readPreferences();
  preferences.providers = { ...preferences.providers, [id]: PreferenceSchema.parse(thread) };
  providerSequences.set(id, sequence);
  if (sequence > lastSuccessfulSequence) {
    preferences.lastProviderInstanceId = id;
    lastSuccessfulSequence = sequence;
  }
  try {
    window.localStorage.setItem(STORAGE_KEY, JSON.stringify(preferences));
  } catch {
    // A storage failure must not turn an already saved Thread configuration into a failed edit.
  }
}

function permissions(entry: ProviderSettingsEntry, saved?: Preference) {
  return {
    runtimeMode: normalizeChatRuntimeMode(
      saved?.runtimeMode ?? 'provider-default',
      entry.snapshot?.runtimeModes,
      entry.snapshot?.defaultRuntimeMode,
    ),
    autoAcceptPermissions:
      saved?.autoAcceptPermissions === true &&
      entry.snapshot?.supportsAutoAcceptPermissions === true,
  };
}

/** Restores parameters only for the explicitly chosen model, and permissions only for its Provider. */
export function restoreChatSelection(selection: ModelSelection, entry: ProviderSettingsEntry) {
  const saved = readPreferences().providers[selection.instanceId];
  const model = entry.snapshot?.models.find(({ id }) => id === selection.model);
  const restored = {
    ...selection,
    options: saved?.modelId === selection.model ? saved.modelOptions : selection.options,
  };
  return {
    selection: model ? normalizeModelSelection(restored, model) : selection,
    ...permissions(entry, saved),
  };
}

/** Resolves remembered defaults against the destination catalog, leaving global fallback to Runtime. */
export function newChatSelection(entries: readonly ProviderSettingsEntry[]) {
  const preferences = readPreferences();
  const entry = entries.find(
    ({ config, snapshot }) =>
      config.instanceId === preferences.lastProviderInstanceId &&
      config.enabled &&
      snapshot &&
      (snapshot.status === 'ready' || snapshot.modelsStale === true),
  );
  const defaults = {
    runtimeMode: 'provider-default' as const,
    interactionMode: 'default' as const,
  };
  if (!entry) return defaults;
  const saved = preferences.providers[entry.config.instanceId];
  const models = entry.snapshot!.models.filter(
    ({ availability }) => availability !== 'unavailable',
  );
  const model =
    models.find(({ id }) => id === saved?.modelId) ??
    models.find(({ isDefault }) => isDefault) ??
    models[0];
  if (!model) return defaults;
  const restored = restoreChatSelection(
    { instanceId: entry.config.instanceId, model: model.id },
    entry,
  );
  return {
    ...defaults,
    providerInstanceId: restored.selection.instanceId,
    modelId: restored.selection.model,
    modelOptions: restored.selection.options ?? {},
    runtimeMode: restored.runtimeMode,
    autoAcceptPermissions: restored.autoAcceptPermissions,
  };
}
