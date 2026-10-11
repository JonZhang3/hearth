import type { WorkspaceAgentActivity, WorkspaceRemovalBlocker } from '@hearth/contracts';

/** Only volatile work must finish before upgrading; completed plans are already persisted. */
export function relayUpgradeBlockers(input: {
  hasDirtyDrafts: boolean;
  hasRunningTerminals: boolean;
  hasScriptRuns: boolean;
  agentActivities: readonly WorkspaceAgentActivity[];
}): WorkspaceRemovalBlocker[] {
  const blockers: WorkspaceRemovalBlocker[] = [];
  if (input.hasDirtyDrafts) blockers.push('dirty-draft');
  if (input.hasRunningTerminals || input.hasScriptRuns) blockers.push('running-terminal');
  if (
    input.agentActivities.some((activity) =>
      ['working', 'connecting', 'waiting-permission', 'waiting-input'].includes(activity),
    )
  )
    blockers.push('running-agent');
  return blockers;
}
