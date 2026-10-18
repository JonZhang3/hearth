import type { WorkspaceId } from '@hearth/contracts';
import type { ChatTurnProgressRow } from './chat-timeline';
import { ChatTaskPlan } from './chat-task-plan';
import { ChatAgentTimelineActivity } from './chat-agent-timeline-activity';
import { ChatTurnChanges } from './chat-turn-changes';

/** Each settled progress group has its own disclosure; changes remain below both groups. */
export function ChatTurnProgress({
  row,
  workspaceId,
  onExpandedChange,
}: {
  row: ChatTurnProgressRow;
  workspaceId: WorkspaceId;
  onExpandedChange(disclosureId: string, expanded: boolean, anchor: HTMLElement): void;
}) {
  const threadId = (row.tasks[0] ?? row.agents[0])!.threadId;
  return (
    <div>
      <div className="space-y-2">
        {row.agents.map((activity) => (
          <ChatAgentTimelineActivity
            key={activity.id}
            activity={activity}
            workspaceId={workspaceId}
            showTurnChanges={false}
            onExpandedChange={(expanded, anchor) =>
              onExpandedChange(`agent-list:${activity.id}`, expanded, anchor)
            }
          />
        ))}
        {row.tasks.map((activity) => (
          <ChatTaskPlan
            key={activity.id}
            activity={activity}
            settled
            onExpandedChange={(expanded, anchor) =>
              onExpandedChange(`task-list:${activity.id}`, expanded, anchor)
            }
          />
        ))}
      </div>
      <ChatTurnChanges workspaceId={workspaceId} threadId={threadId} turnId={row.turnId} />
    </div>
  );
}
