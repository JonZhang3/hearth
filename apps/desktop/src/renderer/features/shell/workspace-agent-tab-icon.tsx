import { HugeiconsIcon } from '@hugeicons/react';
import { Chat01Icon, ComputerTerminal01Icon } from '@hugeicons/core-free-icons';
import type { ChatTab, TerminalTab } from '@hearth/contracts';
import { useAppStore } from '../../store/app-store';
import { ProviderIcon } from '../providers/provider-icons';
import { providerDisplayName } from '../providers/provider-presentation';

/** Displays the selected Provider for the conversation even before its first response. */
export function ChatProviderTabIcon({ tab }: { tab: ChatTab }) {
  const kind = useAppStore((state) => {
    const summary = state.workspaceAgentSummaries.find(
      (agent) => agent.kind === 'chat' && agent.threadId === tab.threadId,
    );
    const instanceId = state.chatThreads[tab.threadId]?.snapshot?.thread.providerInstanceId;
    return (
      summary?.providerKind ??
      state.providerEntries.find((entry) => entry.config.instanceId === instanceId)?.config.kind
    );
  });
  return kind ? (
    <ProviderIcon
      kind={kind}
      displayName={providerDisplayName(kind)}
      showTitle={false}
      className="size-3.5"
    />
  ) : (
    <HugeiconsIcon icon={Chat01Icon} className="size-3.5" aria-hidden="true" />
  );
}

/** Displays live Provider identity and activity for the active pane in a Terminal tab. */
export function TerminalAgentTabIcon({ tab }: { tab: TerminalTab }) {
  const session = useAppStore((state) =>
    Object.values(state.terminalSessions).find(
      (candidate) => candidate.tabId === tab.id && candidate.paneId === tab.activePaneId,
    ),
  );
  if (!session?.agent) {
    return (
      <span className="grid size-4 shrink-0 place-items-center">
        <HugeiconsIcon icon={ComputerTerminal01Icon} className="size-4" aria-hidden="true" />
      </span>
    );
  }
  const waiting =
    session.agent.activity === 'waiting-input' || session.agent.activity === 'waiting-permission';
  return (
    <span className="relative grid size-4 shrink-0 place-items-center">
      <ProviderIcon
        kind={session.agent.kind}
        displayName={providerDisplayName(session.agent.kind)}
        className="size-3.5"
      />
      {session.agent.activity === 'working' ? (
        <span className="absolute -top-0.5 -right-0.5 size-1.5 animate-pulse rounded-full bg-primary ring-2 ring-background" />
      ) : null}
      {waiting ? (
        <span className="absolute -top-0.5 -right-0.5 size-1.5 rounded-full bg-amber-500 ring-2 ring-background" />
      ) : null}
    </span>
  );
}
