import '../src/renderer/index.css';
import { createRoot } from 'react-dom/client';
import { useRef } from 'react';
import {
  WorkspaceIdSchema,
  WorkspaceAgentSummarySchema,
  type AgentHistoryRead,
  type Workspace,
  type WorkspaceAgentSummary,
} from '@hearth/contracts';
import { Sidebar, SidebarContent, SidebarProvider } from '@hearth/ui/components/sidebar';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { VirtualAgentRows } from '../src/renderer/features/shell/sidebar-agent-history';
import { useSidebarFx, collapseSidebarFxSlot } from '../src/renderer/features/shell/sidebar-fx';
import {
  agentNavigation,
  EMPTY_AGENT_NAVIGATION,
  useAgentNavigation,
} from '../src/renderer/store/agent-navigation';
import { initializeI18n } from '../src/renderer/i18n';

const workspaceId = WorkspaceIdSchema.parse('sidebar-history');
const workspace: Workspace = {
  id: workspaceId,
  projectId: 'history-project' as Workspace['projectId'],
  path: '/tmp/history',
  branch: 'main',
  head: 'abc',
  isMainWorktree: true,
  availability: 'available',
};
const now = '2026-10-21T00:00:00.000Z';
const items = Array.from({ length: 27 }, (_, index) =>
  WorkspaceAgentSummarySchema.parse({
    kind: 'chat',
    threadId: `chat-${String(27 - index).padStart(3, '0')}`,
    workspaceId,
    tabId: null,
    title: `Conversation ${index + 1}`,
    providerKind: 'codex',
    providerInstanceId: null,
    modelId: null,
    activity: 'idle',
    createdAt: now,
    updatedAt: now,
    sortAt: now,
    lastResponseAt: now,
    completionId: null,
    sequence: 1,
  }),
);
let historySequence = 1;
let failNext = false;
let latency = 0;
const reads: AgentHistoryRead[] = [];

function publishHistoryChange(summary: WorkspaceAgentSummary): string {
  agentNavigation.receive({
    runtimeInstanceId: 'sidebar-runtime',
    sequence: historySequence,
    event: {
      type: 'agent.navigation.changed',
      eventId: String(historySequence),
      createdAt: summary.sortAt,
      changes: [
        { operation: 'upsert', summary, active: true },
        { operation: 'invalidate', workspaceId },
      ],
    },
  });
  return summary.threadId;
}
Object.assign(window, {
  hearth: {
    getAgentNavigationSnapshot: async () => ({
      runtimeInstanceId: 'sidebar-runtime',
      sequence: historySequence,
      items: [],
    }),
    getAgentHistory: async (input: AgentHistoryRead) => {
      reads.push(input);
      await new Promise((resolve) => setTimeout(resolve, latency));
      if (failNext) {
        failNext = false;
        throw new Error('History temporarily unavailable');
      }
      const start = input.cursor
        ? items.findIndex((item) => item.threadId === input.cursor!.threadId) + 1
        : 0;
      const page = items.slice(start, start + 8);
      const last = page.at(-1)!;
      return {
        runtimeInstanceId: 'sidebar-runtime',
        sequence: historySequence,
        workspaceId,
        items: page,
        nextCursor:
          start + 8 < items.length ? { sortAt: last.sortAt, threadId: last.threadId } : null,
      };
    },
  },
  sidebarHistory: {
    reads,
    order: () => items.map((item) => item.threadId),
    promote: (index: number) => {
      const previous = items.splice(index, 1)[0]!;
      historySequence++;
      const promoted = {
        ...previous,
        sortAt: new Date(Date.parse(now) + historySequence * 1000).toISOString(),
        sequence: historySequence,
      };
      items.unshift(promoted);
      return publishHistoryChange(promoted);
    },
    create: () => {
      historySequence++;
      const created = WorkspaceAgentSummarySchema.parse({
        ...items[0],
        threadId: `new-chat-${historySequence}`,
        tabId: `new-tab-${historySequence}`,
        title: 'New Chat',
        sortAt: new Date(Date.parse(now) + historySequence * 1000).toISOString(),
        sequence: 1,
      });
      items.unshift(created);
      return publishHistoryChange(created);
    },
    replaceEmpty: (withDepartureSlot: boolean | 'manual' = false) => {
      const removed = items.shift()!;
      if (withDepartureSlot) {
        useSidebarFx.setState({
          slots: new Map([[`chat:${removed.threadId}`, 'hold']]),
          layoutAnimating: withDepartureSlot === 'manual',
        });
        if (withDepartureSlot !== 'manual')
          setTimeout(() => useSidebarFx.setState({ slots: new Map() }), 500);
      }
      historySequence++;
      agentNavigation.receive({
        runtimeInstanceId: 'sidebar-runtime',
        sequence: historySequence,
        event: {
          type: 'agent.navigation.changed',
          eventId: String(historySequence),
          createdAt: now,
          changes: [
            { operation: 'remove', workspaceId, key: `chat:${removed.threadId}` },
            { operation: 'upsert', summary: items[0]!, active: true },
            { operation: 'invalidate', workspaceId },
          ],
        },
      });
      return removed.threadId;
    },
    finishDeparture: () => {
      for (const key of useSidebarFx.getState().slots.keys()) collapseSidebarFxSlot(key);
    },
    fail: () => {
      failNext = true;
    },
    delay: (ms: number) => {
      latency = ms;
    },
    state: () => useAgentNavigation.getState().workspaces[workspaceId],
  },
});

function Fixture() {
  const scrollRef = useRef<HTMLDivElement>(null);
  const navigation = useAgentNavigation(
    (state) => state.workspaces[workspaceId] ?? EMPTY_AGENT_NAVIGATION,
  );
  return (
    <TooltipProvider delayDuration={0}>
      <SidebarProvider style={{ '--sidebar-width': '280px' } as React.CSSProperties}>
        <Sidebar collapsible="none" className="h-screen">
          <SidebarContent ref={scrollRef} data-testid="history-scroll">
            <div className="p-4 text-muted-foreground">Workspace</div>
            <VirtualAgentRows
              workspace={workspace}
              navigation={navigation}
              scrollRef={scrollRef}
              renderAgent={(item) => (
                <li>
                  <button
                    className="ml-4 mr-1.5 h-7 w-[calc(100%-22px)] rounded-full px-3 text-left"
                    data-chat={item.threadId}
                  >
                    {item.title}
                  </button>
                </li>
              )}
            />
            <div className="h-96 shrink-0 p-4 text-muted-foreground">Other workspaces</div>
          </SidebarContent>
        </Sidebar>
      </SidebarProvider>
    </TooltipProvider>
  );
}
await initializeI18n(['zh-CN']);
const root = document.createElement('div');
document.body.append(root);
createRoot(root).render(<Fixture />);
