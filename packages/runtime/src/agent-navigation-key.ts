import type { WorkspaceAgentSummary } from '@hearth/contracts';

/** Uses the same identity for event removal, cache ownership and Renderer navigation. */
export function agentNavigationKey(summary: WorkspaceAgentSummary): string {
  return summary.kind === 'chat'
    ? `chat:${summary.threadId}`
    : `terminal:${summary.workspaceId}:${summary.paneId}`;
}

/** Owns bounded summary projections and semantic changes independently of message streaming. */
