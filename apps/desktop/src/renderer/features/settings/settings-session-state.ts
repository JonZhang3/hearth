import type { ProviderInstanceId } from '@hearth/contracts';

interface ArchivedChatViewState {
  project?: string;
  provider?: string;
  query: string;
}

interface EnvironmentDraft {
  sourceName: string;
  targetName: string;
}

let searchQuery = '';
const scrollTopBySection = new Map<string, number>();
let archivedChatView: ArchivedChatViewState = { query: '' };
const expandedProviders = new Set<ProviderInstanceId>();
const environmentDrafts = new Map<ProviderInstanceId, EnvironmentDraft>();
const showHiddenModels = new Map<ProviderInstanceId, boolean>();

export const readSettingsSearchQuery = () => searchQuery;
export const writeSettingsSearchQuery = (value: string) => {
  searchQuery = value;
};
export const readSettingsScrollTop = (section: string) => scrollTopBySection.get(section) ?? 0;
export const writeSettingsScrollTop = (section: string, value: number) => {
  scrollTopBySection.set(section, value);
};
export const readArchivedChatViewState = () => archivedChatView;
export const writeArchivedChatViewState = (value: ArchivedChatViewState) => {
  archivedChatView = value;
};
export const readProviderExpanded = (instanceId: ProviderInstanceId) =>
  expandedProviders.has(instanceId);
export const writeProviderExpanded = (instanceId: ProviderInstanceId, expanded: boolean) => {
  if (expanded) expandedProviders.add(instanceId);
  else expandedProviders.delete(instanceId);
};
export const readEnvironmentDraft = (instanceId: ProviderInstanceId): EnvironmentDraft =>
  environmentDrafts.get(instanceId) ?? { sourceName: '', targetName: '' };
export const writeEnvironmentDraft = (instanceId: ProviderInstanceId, value: EnvironmentDraft) => {
  if (value.sourceName || value.targetName) environmentDrafts.set(instanceId, value);
  else environmentDrafts.delete(instanceId);
};
export const readShowHiddenModels = (instanceId: ProviderInstanceId) =>
  showHiddenModels.get(instanceId) ?? false;
export const writeShowHiddenModels = (instanceId: ProviderInstanceId, value: boolean) => {
  showHiddenModels.set(instanceId, value);
};
export function clearProviderSettingsSessionState(instanceId: ProviderInstanceId): void {
  expandedProviders.delete(instanceId);
  environmentDrafts.delete(instanceId);
  showHiddenModels.delete(instanceId);
}
