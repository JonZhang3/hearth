import { createBrowserAnnotationChatContext } from '../../src/renderer/features/browser/browser-annotation-context';
import { useBrowserWorkspaceState } from '../../src/renderer/features/browser/browser-workspace-state';
import { SshAuthenticationDialog } from '../../src/renderer/features/settings/ssh-settings';
import {
  attachChatContext,
  ChatContextTargetDialog,
  requestChatContext,
} from '../../src/renderer/features/chat/chat-context-target';
import { Toaster, toast } from '@hearth/ui/components/sonner';
import {
  $getRoot,
  $createParagraphNode,
  $createTextNode,
  UNDO_COMMAND,
  HISTORY_PUSH_TAG,
} from 'lexical';
import {
  tabSurfaces,
  tabWindows,
  tabTargetKey,
} from '../../src/renderer/features/detached-tabs/tab-hosts';
import { useRef } from 'react';
import { createRoot } from 'react-dom/client';
import { I18nextProvider } from 'react-i18next';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { ThemeProvider } from '../../src/renderer/theme/theme-provider';
import { desktopI18n, initializeI18n } from '../../src/renderer/i18n';
import { useAppStore } from '../../src/renderer/store/app-store';
import {
  initializeDetachedTabs,
  openDetachedTab,
} from '../../src/renderer/features/detached-tabs/detached-tab-state';
import { RetainedChatLayer } from '../../src/renderer/features/chat/retained-chat-layer';
import { RetainedTerminalLayer } from '../../src/renderer/features/terminal/retained-terminal-layer';
import { WorkspaceSurfacePlane } from '../../src/renderer/features/shell/workspace-tab-surfaces';
import { Terminal } from '@xterm/xterm';
import '../../src/renderer/index.css';
import '@xterm/xterm/css/xterm.css';

const instances = new Set<Terminal>();
const originalOpen = Terminal.prototype.open;
Terminal.prototype.open = function (...args) {
  instances.add(this);
  return originalOpen.apply(this, args);
};
function Fixture() {
  const root = useRef<HTMLDivElement>(null);
  const session = useAppStore((state) => state.workspaceSession);
  const projects = useAppStore((state) => state.projects);
  return (
    <I18nextProvider i18n={desktopI18n}>
      <ThemeProvider>
        <TooltipProvider>
          <div ref={root} data-workspace-surface-root className="relative h-dvh w-full">
            {session?.tabs.map((tab, index) => (
              <div
                key={tab.id}
                data-workspace-tab-anchor={tab.id}
                style={{ position: 'absolute', left: index * 450, top: 0, width: 450, height: 700 }}
              />
            ))}
            <WorkspaceSurfacePlane
              layoutRootRef={root}
              anchorRevision={session?.workspaceId ?? 'none'}
              tabIds={session?.tabs.map((tab) => tab.id) ?? []}
            >
              <RetainedChatLayer projects={projects} currentSession={session} workbenchVisible />
              <RetainedTerminalLayer
                projects={projects}
                currentSession={session}
                workbenchVisible
                foregroundActive
                onDefaultTitleResolved={(workspaceId, tabId, title) =>
                  void useAppStore.getState().resolveDefaultTerminalTitle(workspaceId, tabId, title)
                }
                onTitleChange={(workspaceId, tabId, title) =>
                  useAppStore.getState().setTerminalTitle(workspaceId, tabId, title)
                }
              />
            </WorkspaceSurfacePlane>
          </div>
          <SshAuthenticationDialog />
          <ChatContextTargetDialog />
          <Toaster />
        </TooltipProvider>
      </ThemeProvider>
    </I18nextProvider>
  );
}
Object.assign(window, {
  fixture: {
    toast,
    store: useAppStore,
    open: openDetachedTab,
    instances,
    attachChatContext,
    requestChatContext,
    annotationContext: createBrowserAnnotationChatContext,
    browserState: useBrowserWorkspaceState,
    inspect(target: any) {
      const key = tabTargetKey(target),
        surface = tabSurfaces.get(key)!,
        child = tabWindows.get(key)!;
      const node = surface.container,
        editor = node.querySelector('[contenteditable=true]') as any;
      const owner = window as any;
      owner.__identity ??= {};
      const old = owner.__identity[target.tabId],
        lexical = editor?.__lexicalEditor;
      if (!old) owner.__identity[target.tabId] = { node, lexical };
      return {
        same: !old || old.node === node,
        sameEditor: !old || old.lexical === lexical,
        adopted: node.ownerDocument === child.document,
        opener: child.opener === window,
        terminal: node.querySelectorAll('.xterm').length,
        editor: !!editor,
        title: child.document.querySelector('[data-detached-window-subtitle]')?.textContent,
        header: !!child.document.querySelector('header'),
        drag: child
          .getComputedStyle(child.document.querySelector('header')!)
          .getPropertyValue('-webkit-app-region'),
        storeShared:
          !(child as any).fixture &&
          !!useAppStore
            .getState()
            .workspaceSessions[target.workspaceId]?.tabs.some((tab) => tab.id === target.tabId),
      };
    },
    editor() {
      return (
        [...tabSurfaces.values()]
          .find((surface) => surface.container.querySelector('[contenteditable=true]'))
          ?.container.querySelector('[contenteditable=true]') as any
      )?.__lexicalEditor;
    },
    edit(value: string) {
      const editor = (window as any).fixture.editor();
      editor.update(
        () => {
          $getRoot()
            .clear()
            .append($createParagraphNode().append($createTextNode(value)));
        },
        { discrete: true, tag: HISTORY_PUSH_TAG },
      );
    },
    undo() {
      (window as any).fixture.editor().dispatchCommand(UNDO_COMMAND, undefined);
    },
    editorText() {
      return (window as any).fixture
        .editor()
        .getEditorState()
        .read(() => $getRoot().getTextContent());
    },
    async boot(data: any) {
      await initializeI18n(['en']);
      useAppStore.setState({ ...data, workspaceLoading: false });
      initializeDetachedTabs();
      createRoot(document.getElementById('root')!).render(<Fixture />);
    },
  },
});
