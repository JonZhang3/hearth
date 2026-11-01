import '../src/renderer/index.css';
import { useState } from 'react';
import { createRoot } from 'react-dom/client';
import { WorkspaceIdSchema, type WorkspaceSidebarTool } from '@hearth/contracts';
import {
  createWorkspaceSession,
  openWorkspaceSidebarTool,
  closeWorkspaceSidebarTool,
  reorderWorkspaceSidebarTabs,
} from '@hearth/core';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { WorkspaceTabLayout } from '../src/renderer/features/shell/workspace-tab-layout';
import { initializeI18n } from '../src/renderer/i18n';

const tools = ['file-explorer', 'source-control'] as const;
const noop = () => {};
function Fixture() {
  const [session, setSession] = useState(() =>
    createWorkspaceSession(WorkspaceIdSchema.parse('sidebar-tools')),
  );
  const open = (tool: WorkspaceSidebarTool) =>
    setSession((value) => openWorkspaceSidebarTool(value, tool));
  return (
    <TooltipProvider>
      <div style={{ width: 1100, height: 700, display: 'flex' }}>
        <WorkspaceTabLayout
          session={session}
          mainMinWidth={320}
          mainAriaLabel="Main"
          sidebarAriaLabel="Tools"
          sidebarVisible={session.sidebar.visible}
          sidebarWidth={360}
          sidebarTools={session.sidebar.openTools.map((id) => ({
            id,
            label: id,
            icon: null,
            content: <textarea data-tool-content={id} defaultValue={id} />,
          }))}
          endContent={
            <>
              {tools.map((tool) => (
                <button key={tool} data-open-tool={tool} onClick={() => open(tool)}>
                  {tool}
                </button>
              ))}
              <button
                data-toggle-sidebar
                onClick={() =>
                  setSession((value) => ({
                    ...value,
                    sidebar: { ...value.sidebar, visible: !value.sidebar.visible },
                  }))
                }
              >
                Toggle
              </button>
            </>
          }
          emptyContent={<div>Conversation</div>}
          createControl={() => null}
          renderTabContent={() => null}
          renderTabIcon={() => null}
          getTabTitle={(tab) => tab.title}
          onActivateTool={open}
          onCloseTool={(tool) => setSession((value) => closeWorkspaceSidebarTool(value, tool))}
          onActivateTab={noop}
          onPinTab={noop}
          onCloseTab={noop}
          onMoveTab={noop}
          onReorderTabs={noop}
          onReorderSidebarTabs={(ids) => setSession((value) => reorderWorkspaceSidebarTabs(value, ids))}
          onResizeSplit={noop}
        />
      </div>
    </TooltipProvider>
  );
}
const wait = () => new Promise((resolve) => setTimeout(resolve, 350));
function assert(value: unknown, message: string): asserts value {
  if (!value) throw new Error(message);
}
async function run() {
  await initializeI18n(['en']);
  createRoot(document.getElementById('root')!).render(<Fixture />);
  await wait();
  assert(!document.querySelector('[data-tool-content]'), 'Default tools mounted');
  const open = (tool: string) =>
    document.querySelector<HTMLButtonElement>(`[data-open-tool="${tool}"]`)!.click();
  open('source-control');
  await wait();
  const source = document.querySelector<HTMLTextAreaElement>(
    '[data-tool-content="source-control"]',
  )!;
  assert(source, 'Source Control did not open');
  source.value = 'retained content';
  open('file-explorer');
  await wait();
  open('source-control');
  await wait();
  assert(
    document.querySelector('[data-tool-content="source-control"]') === source &&
      source.value === 'retained content',
    'Switching tools remounted Source Control',
  );
  const tabs = () => Array.from(document.querySelectorAll<HTMLButtonElement>(
    '[data-workspace-tab-sidebar] [role="tab"]',
  ));
  const sourceTab = tabs().find((tab) => tab.textContent?.includes('source-control'))!;
  sourceTab.dispatchEvent(new KeyboardEvent('keydown', {
    key: 'ArrowRight', altKey: true, bubbles: true,
  }));
  await wait();
  assert(tabs()[1]?.textContent?.includes('source-control'), 'Tool order did not change');
  assert(document.querySelector('[data-tool-content="source-control"]') === source,
    'Reordering remounted Source Control');
  const dragTab = tabs()[1]!;
  const from = dragTab.getBoundingClientRect();
  const to = tabs()[0]!.getBoundingClientRect();
  for (const [type, x] of [
    ['pointerdown', from.x + from.width / 2],
    ['pointermove', to.x + to.width / 2],
    ['pointerup', to.x + to.width / 2],
  ] as const) {
    dragTab.dispatchEvent(new PointerEvent(type, {
      bubbles: true, pointerId: 1, button: 0, buttons: type === 'pointerup' ? 0 : 1,
      clientX: x, clientY: from.y + from.height / 2,
    }));
    await wait();
  }
  assert(tabs()[0]?.textContent?.includes('source-control'), 'Pointer drag did not reorder tool');
  document.querySelector<HTMLButtonElement>('[data-toggle-sidebar]')!.click();
  await wait();
  open('source-control');
  await wait();
  assert(
    document.querySelector('[data-tool-content="source-control"]') === source,
    'Hiding Sidebar remounted Source Control',
  );
  const close = document.querySelector<HTMLButtonElement>(
    'button[aria-label="Close source-control"]',
  );
  assert(close, 'Tool tab has no close control');
  close.click();
  await wait();
  assert(
    !document.querySelector('[data-tool-content="source-control"]'),
    'Closing tool retained its page',
  );
  assert(
    document.querySelector('[data-tool-content="file-explorer"]'),
    'Closing tool removed its neighbor',
  );
  document.querySelector<HTMLButtonElement>('button[aria-label="Close file-explorer"]')!.click();
  await wait();
  assert(
    document.querySelector('[data-workspace-tab-sidebar]')?.getAttribute('aria-hidden') === 'true',
    'Last close did not hide Sidebar',
  );
  open('file-explorer');
  await wait();
  assert(
    document.querySelector('[data-tool-content="file-explorer"]'),
    'Closed tool failed to reopen',
  );
  console.log('SIDEBAR_TOOLS:PASS on-demand tools, close controls and retained content');
}
void run().catch((error) => console.log(`SIDEBAR_TOOLS:FAIL ${error.stack ?? error}`));
