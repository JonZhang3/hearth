import {
  ChatAgentExecutionSchema,
  ChatAgentTurnSummarySchema,
  type ChatActivity,
  type WorkspaceId,
} from '@hearth/contracts';
import { useTranslation } from 'react-i18next';
import { useAppStore } from '../../store/app-store';
import { ChatAgentList } from './chat-agent-track';

/** Both timeline entry points share the existing right-side detail navigation. */
export function ChatAgentTimelineActivity({
  activity,
  workspaceId,
}: {
  activity: ChatActivity;
  workspaceId: WorkspaceId;
}) {
  const { t } = useTranslation();
  const workspace = useAppStore((state) =>
    state.projects.flatMap((project) => project.workspaces).find((item) => item.id === workspaceId),
  );
  const openSubagent = useAppStore((state) => state.openSubagent);
  const manageChatAgent = useAppStore((state) => state.manageChatAgent);
  const currentAgents = useAppStore(
    (state) => state.chatThreads[activity.threadId]?.snapshot?.agents,
  );
  const summary = activity.eventType === 'chat.agent.summary';
  const execution = ChatAgentExecutionSchema.safeParse(activity.payload);
  const list = ChatAgentTurnSummarySchema.safeParse(activity.payload);
  const executions = summary
    ? list.success
      ? list.data.executions
      : []
    : execution.success
      ? [execution.data]
      : [];
  if (!executions.length) return null;
  return (
    <ChatAgentList
      agents={executions.map((item) => item.agent)}
      currentAgents={currentAgents}
      summary={summary}
      label={
        summary
          ? undefined
          : t(
              execution.success && execution.data.continued
                ? 'chat.agents.continued'
                : 'chat.agents.created',
            )
      }
      readOnly={activity.payload.historical === true}
      onOpen={(agent) => {
        if (workspace) void openSubagent(workspace, activity.threadId, agent);
      }}
      onAction={(agent, action) => {
        if (agent.threadId)
          void manageChatAgent({
            parentThreadId: activity.threadId,
            threadId: agent.threadId,
            action,
          });
      }}
    />
  );
}
