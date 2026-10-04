import '../src/renderer/index.css';
import { createRef, useState } from 'react';
import { flushSync } from 'react-dom';
import { createRoot } from 'react-dom/client';
import {
  ThreadIdSchema,
  WorkspaceIdSchema,
  type ChatTab,
  type ProjectWithWorkspaces,
  type WorkspaceSession,
} from '@hearth/contracts';
import { TooltipProvider } from '@hearth/ui/components/tooltip';

import { RetainedChatLayer } from '../src/renderer/features/chat/retained-chat-layer';
import { WorkspaceSurfacePlane } from '../src/renderer/features/shell/workspace-tab-surfaces';
import { useAppStore } from '../src/renderer/store/app-store';
import { disposeResponseFixture, mountResponseFixture } from './chat-response.browser-test';

const wait = (ms = 250) => new Promise((resolve) => setTimeout(resolve, ms));
const workspaceA = WorkspaceIdSchema.parse('retained-workspace-a');
const workspaceB = WorkspaceIdSchema.parse('retained-workspace-b');
const threadA = ThreadIdSchema.parse('fixture-chat');
const threadB = ThreadIdSchema.parse('retained-thread-b');
const tabA = {
  id: 'retained-tab-a',
  kind: 'chat',
  status: 'ready',
  threadId: threadA,
  workspaceId: workspaceA,
  title: 'Chat A',
} as ChatTab;
const tabB = {
  id: 'retained-tab-b',
  kind: 'chat',
  status: 'ready',
  threadId: threadB,
  workspaceId: workspaceB,
  title: 'Chat B',
} as ChatTab;

function workspaceSession(workspaceId: typeof workspaceA, tab: ChatTab): WorkspaceSession {
  const groupId = `${workspaceId}:root`;
  return {
    workspaceId,
    tabs: [tab],
    tabGroups: [{ id: groupId, tabIds: [tab.id], activeTabId: tab.id, previewTabId: null }],
    mainLayout: { kind: 'leaf', groupId },
    focusedGroupId: groupId,
    activeTabId: tab.id,
    sidebar: { visible: false, activeTabId: null, activeTool: 'file-explorer', tabIds: [] },
    browser: { recentEntries: [], pendingReferences: [] },
  } as WorkspaceSession;
}

const sessions = {
  a: workspaceSession(workspaceA, tabA),
  b: workspaceSession(workspaceB, tabB),
};
let selectWorkspace: (workspace: 'a' | 'b') => void = () => {};

function Harness({ projects }: { projects: ProjectWithWorkspaces[] }) {
  const [session, setSession] = useState(sessions.a);
  selectWorkspace = (workspace) => flushSync(() => setSession(sessions[workspace]));
  const layoutRootRef = createRef<HTMLDivElement>();
  const activeTabId = session.activeTabId!;
  return (
    <TooltipProvider>
      <div
        ref={layoutRootRef}
        data-workspace-tab-layout-root
        className="relative h-full min-h-0 w-full overflow-hidden"
      >
        <div className="absolute inset-0" data-workspace-tab-anchor={activeTabId} />
        <WorkspaceSurfacePlane
          layoutRootRef={layoutRootRef}
          anchorRevision={`${session.workspaceId}:${activeTabId}`}
          tabIds={[activeTabId]}
        >
          <RetainedChatLayer projects={projects} currentSession={session} workbenchVisible />
        </WorkspaceSurfacePlane>
      </div>
    </TooltipProvider>
  );
}

async function run() {
  await mountResponseFixture();
  disposeResponseFixture();
  const stateA = useAppStore.getState().chatThreads[threadA]!;
  const messages = Array.from({ length: 36 }, (_, index) => ({
    ...stateA.snapshot!.messages[index % stateA.snapshot!.messages.length]!,
    id: `retained-a-${index}`,
    ordinal: index,
    content: `Workspace retention row ${index}\n\n${'Long response content. '.repeat(12)}`,
  }));
  const snapshotA = {
    ...stateA.snapshot!,
    thread: { ...stateA.snapshot!.thread, workspaceId: workspaceA, messageCount: messages.length },
    messages,
  };
  const snapshotB = {
    ...snapshotA,
    thread: { ...snapshotA.thread, id: threadB, workspaceId: workspaceB },
    messages: snapshotA.messages.map((message, index) => ({
      ...message,
      id: `retained-b-${index}`,
      threadId: threadB,
    })),
  };
  const projects = [
    {
      project: { id: 'retained-project' },
      workspaces: [
        { id: workspaceA, path: '/tmp/workspace-a', projectId: 'retained-project' },
        { id: workspaceB, path: '/tmp/workspace-b', projectId: 'retained-project' },
      ],
    },
  ] as ProjectWithWorkspaces[];
  useAppStore.setState({
    projects,
    chatThreads: {
      [threadA]: { ...stateA, snapshot: snapshotA },
      [threadB]: { ...stateA, snapshot: snapshotB },
    },
  });

  createRoot(document.querySelector('#root')!).render(<Harness projects={projects} />);
  await wait(1_000);
  const surfaceA = [...document.querySelectorAll<HTMLElement>('[data-chat-view-key]')].find(
    (element) => element.dataset.chatViewKey?.endsWith(`\0${tabA.id}`),
  );
  const viewportA = surfaceA?.querySelector<HTMLElement>('[data-chat-viewport]');
  if (!surfaceA || !viewportA) throw new Error('Workspace A Chat did not mount');
  viewportA.scrollTop = Math.max(120, viewportA.scrollHeight * 0.35);
  viewportA.dispatchEvent(new Event('scroll'));
  await wait();
  const savedScrollTop = viewportA.scrollTop;
  const visibleMessageId = [...viewportA.querySelectorAll<HTMLElement>('[data-chat-row]')]
    .find(
      (row) =>
        row.dataset.chatRow?.startsWith('message:') &&
        row.getBoundingClientRect().bottom > viewportA.getBoundingClientRect().top,
    )
    ?.dataset.chatRow?.slice('message:'.length);

  selectWorkspace('b');
  await wait(600);
  const hiddenText = surfaceA.textContent;
  const hiddenState = useAppStore.getState().chatThreads[threadA]!;
  const changedMessage = hiddenState.snapshot!.messages.find(
    (message) => message.id === visibleMessageId,
  );
  if (!changedMessage) throw new Error('No visible message for background update');
  // Authoritative updates continue while the retained presentation remains frozen.
  useAppStore.getState().applyChatUpdated({
    type: 'chat.updated',
    eventId: 'background-metadata',
    sequence: hiddenState.observedSequence + 1,
    threadId: threadA,
    workspaceId: workspaceA,
    createdAt: new Date().toISOString(),
    thread: {
      ...hiddenState.snapshot!.thread,
      title: 'Updated in background',
      draft: 'background draft',
    },
    messages: [
      {
        ...changedMessage,
        content: changedMessage.content.replace(
          'Workspace retention row',
          'Background updated row',
        ),
      },
    ],
  });
  await wait(100);
  if (surfaceA.textContent !== hiddenText)
    throw new Error('Hidden Chat presentation continued rendering');
  selectWorkspace('a');
  await wait(50);
  const returnedSurface = [...document.querySelectorAll<HTMLElement>('[data-chat-view-key]')].find(
    (element) => element.dataset.chatViewKey?.endsWith(`\0${tabA.id}`),
  );
  const immediateScrollTop = viewportA.scrollTop;
  await wait(600);
  const finalScrollTop = viewportA.scrollTop;
  if (!surfaceA.textContent?.includes('Background updated row'))
    throw new Error('Foreground Chat did not apply the latest snapshot');
  const passed =
    returnedSurface === surfaceA &&
    Math.abs(immediateScrollTop - savedScrollTop) < 1 &&
    Math.abs(finalScrollTop - savedScrollTop) < 1;
  if (!passed)
    throw new Error(
      JSON.stringify({
        sameSurface: returnedSurface === surfaceA,
        savedScrollTop,
        immediateScrollTop,
        finalScrollTop,
      }),
    );
  console.log(`CHAT_WORKSPACE_RETENTION:PASS same DOM and scrollTop=${savedScrollTop.toFixed(2)}`);
}

void run().catch((error) => {
  console.error(`CHAT_WORKSPACE_RETENTION:FAIL ${String(error)}`);
});
