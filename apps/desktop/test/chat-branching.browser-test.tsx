import '../src/renderer/index.css';
import { createRoot } from 'react-dom/client';
import { useState } from 'react';
import {
  ChatTabSchema,
  ThreadIdSchema,
  WorkspaceIdSchema,
  type ChatThreadSnapshot,
  type ChatBranchInput,
  type ChatEditDraftInput,
  type ChatVersionSelectInput,
  type WorkspaceSession,
} from '@hearth/contracts';
import { createWorkspaceSession } from '@hearth/core';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { Toaster, toast } from '@hearth/ui/components/sonner';
import { ChatView } from '../src/renderer/features/chat/chat-view';
import { useAppStore } from '../src/renderer/store/app-store';
import { mountResponseFixture, disposeResponseFixture } from './chat-response.browser-test';
declare global {
  interface Window {
    branchCaptureDone?: boolean;
    branchCaptureTheme?: (theme: 'light' | 'dark') => void;
    branchHideEditor?: (hidden: boolean) => void;
  }
}

const sourceId = ThreadIdSchema.parse('fixture-chat');
const workspaceId = WorkspaceIdSchema.parse('fixture-workspace');
const checks: string[] = [];
const wait = (ms = 40) => new Promise((resolve) => setTimeout(resolve, ms));
async function until(check: () => boolean, name: string) {
  for (let n = 0; n < 150; n++) {
    if (check()) return;
    await wait();
  }
  throw new Error(name);
}
function check(name: string, value: unknown) {
  if (!value) throw new Error(name);
  checks.push(name);
}
function button(label: string) {
  return document.querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`);
}
function textButton(label: string) {
  return [...document.querySelectorAll<HTMLButtonElement>('button')].find(
    (item) => item.textContent === label,
  );
}
function Fixture() {
  const [hidden, setHidden] = useState(false);
  window.branchHideEditor = setHidden;
  const tab = useAppStore((state) =>
    state.workspaceSession!.tabs.find((item) => item.id === state.workspaceSession!.activeTabId),
  );
  return (
    <TooltipProvider>
      <Toaster />
      {!hidden && tab?.kind === 'chat' ? <ChatView key={tab.threadId} tab={tab} /> : null}
    </TooltipProvider>
  );
}
async function run() {
  await mountResponseFixture();
  const initial = structuredClone(useAppStore.getState().chatThreads[sourceId]!.snapshot!);
  disposeResponseFixture();
  initial.thread.interactionMode = 'default';
  initial.activities = [];
  initial.pendingInteractions = [];
  initial.thread.latestTurn = null;
  initial.thread.editDraft = undefined;
  const image = {
    id: 'a4d79aa7-10ba-41df-b5c0-04a8b306e0a7',
    name: 'image.png',
    mimeType: 'image/png' as const,
    sizeBytes: 68,
  };
  initial.messages[0]!.document = {
    version: 1,
    contexts: [],
    images: [image],
    files: [
      {
        id: 'c5844649-7c42-4999-92dd-32968fd73f0c',
        name: 'notes.txt',
        mimeType: 'text/plain',
        sizeBytes: 20,
      },
    ],
  };
  const base = createWorkspaceSession(workspaceId);
  const sourceTab = ChatTabSchema.parse({
    id: 'source-tab',
    kind: 'chat',
    status: 'ready',
    threadId: sourceId,
    workspaceId,
    title: 'Chat',
    createdAt: initial.thread.createdAt,
  });
  let workspace = {
    ...base,
    activeTabId: sourceTab.id,
    tabs: [sourceTab],
    tabGroups: base.tabGroups.map((group) => ({
      ...group,
      tabIds: [sourceTab.id],
      activeTabId: sourceTab.id,
      previewTabId: sourceTab.id,
    })),
  };
  const snapshots = new Map<string, ChatThreadSnapshot>([[sourceId, initial]]);
  let branchCount = 0;
  Object.assign(window.hearth, {
    getWorkspaceSession: async () => workspace,
    updateWorkspaceSession: async (next: WorkspaceSession) => {
      workspace = next;
      return structuredClone(next);
    },
  });
  Object.assign(window.hearth.chat, {
    action: async (_threadId: string, input: { action: string; name?: string }) => {
      if (input.action === 'image.import') {
        await wait(300);
        return {
          action: 'image.import',
          image: { ...image, id: crypto.randomUUID(), name: input.name },
        };
      }
      return input.action === 'image.read'
        ? {
            action: 'image.read',
            image: {
              ...image,
              data: 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+a8MsAAAAASUVORK5CYII=',
            },
          }
        : { action: 'resources', resources: [] };
    },
    importAttachments: async (_threadId: string, files: File[]) => ({
      images: [],
      files: files.map((file) => ({
        id: crypto.randomUUID(),
        name: file.name,
        mimeType: file.type,
        sizeBytes: file.size,
      })),
    }),
    getThread: async (id: string) => snapshots.get(id)!,
    updateEditDraft: async (input: ChatEditDraftInput) => {
      const original = snapshots.get(input.threadId)!;
      const next = {
        ...original,
        snapshotSequence: original.snapshotSequence + 1,
        thread: { ...original.thread, editDraft: input.draft ?? undefined },
      };
      snapshots.set(input.threadId, next);
      return structuredClone(next);
    },
    branch: async (input: ChatBranchInput) => {
      branchCount++;
      const original = snapshots.get(input.threadId)!;
      const id = ThreadIdSchema.parse(`branch-${branchCount}`);
      const copy: ChatThreadSnapshot = structuredClone(original);
      copy.snapshotSequence = 100 + branchCount;
      copy.thread.id = id;
      copy.thread.editDraft = undefined;
      copy.thread.draft = '';
      copy.thread.draftDocument = undefined;
      copy.thread.latestTurn = null;
      copy.messages = copy.messages.map((message) => ({
        ...message,
        id: `${id}-${message.id}` as typeof message.id,
        threadId: id,
        versionKey: message.versionKey ?? message.id,
      }));
      if (input.edit) {
        copy.messages[0] = { ...copy.messages[0]!, content: input.edit.content };
        copy.messages[1] = { ...copy.messages[1]!, content: '新版本的回复' };
        const version = { messageKey: 'user', currentThreadId: id, choices: [sourceId, id] };
        copy.versions = [version];
        original.versions = [{ ...version, currentThreadId: sourceId }];
        original.thread.editDraft = undefined;
        original.snapshotSequence += 1;
        workspace = {
          ...workspace,
          tabs: workspace.tabs.map((tab) =>
            tab.threadId === input.threadId ? { ...tab, threadId: id } : tab,
          ),
        };
      } else {
        copy.versions = [];
        const tab = { ...sourceTab, id: input.tabId, threadId: id };
        workspace = {
          ...workspace,
          activeTabId: tab.id,
          tabs: [...workspace.tabs, tab],
          tabGroups: workspace.tabGroups.map((group) => ({
            ...group,
            tabIds: [...group.tabIds, tab.id],
            activeTabId: tab.id,
          })),
        };
      }
      snapshots.set(id, copy);
      return { workspaceSession: workspace, snapshot: structuredClone(copy) };
    },
    selectVersion: async (input: ChatVersionSelectInput) => {
      workspace = {
        ...workspace,
        tabs: workspace.tabs.map((tab) =>
          tab.threadId === input.threadId ? { ...tab, threadId: input.variantThreadId } : tab,
        ),
      };
      const selected = snapshots.get(input.variantThreadId)!;
      return { workspaceSession: workspace, snapshot: structuredClone(selected) };
    },
  });
  useAppStore.setState({
    workspaceSession: workspace,
    chatThreads: {
      [sourceId]: {
        ...useAppStore.getState().chatThreads[sourceId]!,
        snapshot: initial,
        draft: initial.thread.draft,
        draftDirty: false,
      },
    },
  });
  const host = document.createElement('div');
  host.style.cssText = 'display:flex;flex:1;min-height:0';
  document.body.append(host);
  createRoot(host).render(<Fixture />);
  await until(() => !!button('编辑消息'), 'edit action did not mount');
  button('编辑消息')!.click();
  await until(
    () => !!document.querySelector('[data-chat-message-editor] textarea'),
    'inline editor did not mount',
  );
  check(
    'editing preserves the original reply',
    host.textContent?.includes('你好！我可以协助阅读、分析和修改代码。'),
  );
  check(
    'editing preserves the ordinary Composer draft',
    useAppStore.getState().chatThreads[sourceId]?.draft === '保留的草稿',
  );
  check(
    'editing pins its existing preview Tab',
    useAppStore.getState().workspaceSession?.tabGroups[0]?.previewTabId === null,
  );
  document.documentElement.style.setProperty('--ui-font-size', '16px');
  check(
    'inline editor follows the UI font-size token',
    getComputedStyle(document.querySelector('textarea')!).fontSize === '16px',
  );
  window.branchCaptureTheme = (theme) => useAppStore.getState().setTheme(theme);
  console.log('CHAT_BRANCHING:EDIT_READY');
  await until(() => window.branchCaptureDone === true, 'edit screenshot did not finish');
  const attachmentRegion = () =>
    document.querySelector<HTMLElement>(
      '[data-chat-message-editor] [data-slot="chat-composer-attachments"]',
    )!;
  const preview = attachmentRegion().querySelector<HTMLButtonElement>(
    '[data-chat-image-preview="composer"]',
  )!;
  await until(() => !preview.disabled, 'image preview did not load');
  preview.click();
  await until(
    () => !!document.querySelector('[data-chat-image-lightbox]'),
    'image lightbox did not open',
  );
  check(
    'editing uses the Composer image lightbox',
    !!document.querySelector('[data-chat-image-lightbox]'),
  );
  button('关闭')!.click();
  await until(
    () => !document.querySelector('[data-chat-image-lightbox]'),
    'image lightbox did not close',
  );
  check(
    'editing uses Composer file cards',
    attachmentRegion().querySelector('.group\\/file')?.textContent?.includes('notes.txt'),
  );
  attachmentRegion().querySelector<HTMLButtonElement>('.group\\/file button')!.click();
  await until(
    () => !attachmentRegion().textContent?.includes('notes.txt'),
    'file removal did not update edit document',
  );
  attachmentRegion()
    .querySelector<HTMLButtonElement>('.group\\/image button[data-slot="button"]')!
    .click();
  await until(
    () =>
      !document.querySelector('[data-chat-message-editor] [data-slot="chat-composer-attachments"]'),
    'image removal did not update edit document',
  );
  check(
    'attachment edits preserve original message assets',
    snapshots.get(sourceId)!.messages[0]!.document?.images.length === 1 &&
      snapshots.get(sourceId)!.messages[0]!.document?.files?.length === 1,
  );
  check(
    'attachment edits preserve the ordinary Composer draft',
    useAppStore.getState().chatThreads[sourceId]?.draft === '保留的草稿',
  );
  let editingText = document.querySelector<HTMLTextAreaElement>(
    '[data-chat-message-editor] textarea',
  )!;
  const clipboard = new DataTransfer();
  clipboard.items.add(new File(['image bytes'], 'pasted.png', { type: 'image/png' }));
  clipboard.items.add(new File(['file bytes'], 'pasted.txt', { type: 'text/plain' }));
  const paste = new ClipboardEvent('paste', {
    clipboardData: clipboard,
    bubbles: true,
    cancelable: true,
  });
  editingText.dispatchEvent(paste);
  await until(() => textButton('发送')!.disabled, 'paste upload did not disable Send');
  check(
    'paste imports disable Send without changing its label or input background',
    textButton('发送')!.disabled &&
      getComputedStyle(editingText).backgroundColor === 'rgba(0, 0, 0, 0)',
  );
  window.branchHideEditor!(true);
  await until(
    () => !document.querySelector('[data-chat-message-editor]'),
    'editor did not unmount',
  );
  window.branchHideEditor!(false);
  await until(
    () => !!document.querySelector('[data-chat-message-editor] textarea'),
    'editor did not remount during import',
  );
  check(
    'a remounted editor stays disabled during its pending attachment import',
    document.querySelector<HTMLTextAreaElement>('[data-chat-message-editor] textarea')!.disabled,
  );
  await until(
    () => !useAppStore.getState().chatThreads[sourceId]?.editAttachmentsPending,
    'background edit import did not finish',
  );
  check(
    'attachment imports survive editor unmount',
    useAppStore
      .getState()
      .chatThreads[sourceId]?.snapshot?.thread.editDraft?.document?.images.some(
        (item) => item.name === 'pasted.png',
      ),
  );
  editingText = document.querySelector<HTMLTextAreaElement>('[data-chat-message-editor] textarea')!;
  await until(
    () =>
      !!document.querySelector('[data-chat-message-editor] button[title="pasted.png"]') &&
      !!document.querySelector('[data-chat-message-editor] [title="pasted.txt"]') &&
      !textButton('发送')!.disabled,
    'pasted image and file did not appear',
  );
  check(
    'pasted attachments appear above editable text',
    attachmentRegion().getBoundingClientRect().bottom <= editingText.getBoundingClientRect().top,
  );
  check('attachment paste consumes the clipboard file event', paste.defaultPrevented);
  check(
    'pasting attachments preserves text and source attachments',
    editingText.value === initial.messages[0]!.content &&
      snapshots.get(sourceId)!.messages[0]!.document?.images.length === 1,
  );
  const plain = new DataTransfer();
  plain.setData('text/plain', 'ordinary text');
  const plainPaste = new ClipboardEvent('paste', {
    clipboardData: plain,
    bubbles: true,
    cancelable: true,
  });
  editingText.dispatchEvent(plainPaste);
  check('plain text paste retains native textarea behavior', !plainPaste.defaultPrevented);
  const excessive = new DataTransfer();
  for (let index = 0; index < 8; index++)
    excessive.items.add(new File(['image bytes'], `extra-${index}.png`, { type: 'image/png' }));
  editingText.dispatchEvent(
    new ClipboardEvent('paste', {
      clipboardData: excessive,
      bubbles: true,
      cancelable: true,
    }),
  );
  await until(
    () => !!document.querySelector('[data-sonner-toast][data-type="error"]'),
    'image limit toast did not appear',
  );
  check(
    'edit errors appear in a toast without an inline alert',
    !document.querySelector('[data-chat-message-editor] [role="alert"]'),
  );
  check(
    'paste image capacity includes existing attachments',
    attachmentRegion().querySelectorAll('[data-chat-image-preview="composer"]').length === 1,
  );
  textButton('取消')!.click();
  await until(
    () => !document.querySelector('[data-chat-message-editor]'),
    'cancel did not restore message',
  );
  check(
    'cancel never branches or removes responses',
    branchCount === 0 && snapshots.get(sourceId)!.messages.length === 2,
  );
  button('编辑消息')!.click();
  await until(
    () => !!document.querySelector('[data-chat-message-editor] textarea'),
    'second editor',
  );
  const editor = document.querySelector<HTMLTextAreaElement>(
    '[data-chat-message-editor] textarea',
  )!;
  Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')!.set!.call(
    editor,
    '修改后的消息',
  );
  editor.dispatchEvent(new Event('input', { bubbles: true }));
  await wait(60);
  textButton('发送')!.click();
  await until(
    () => host.textContent?.includes('新版本的回复') === true,
    'new version did not mount',
  );
  check(
    'rerun keeps one stable Tab',
    useAppStore.getState().workspaceSession!.tabs.length === 1 &&
      useAppStore.getState().workspaceSession!.tabs[0]!.id === 'source-tab',
  );
  check(
    'rerun retains the original history',
    snapshots.get(sourceId)!.messages[1]!.content.includes('协助阅读'),
  );
  check(
    'version arrows show both versions',
    !!button('上一个版本') && host.textContent?.includes('2 / 2'),
  );
  button('上一个版本')!.click();
  await until(
    () => host.textContent?.includes('你好！我可以协助阅读、分析和修改代码。') === true,
    'old version did not restore',
  );
  check(
    'old version restores its Composer draft',
    useAppStore.getState().chatThreads[sourceId]!.draft === '保留的草稿',
  );
  await until(() => button('分叉到新聊天')?.disabled === false, 'fork action remained disabled');
  button('分叉到新聊天')!.click();
  await until(
    () => useAppStore.getState().workspaceSession!.tabs.length === 2,
    'fork tab not created',
  );
  check(
    'fork opens an independent Chat with history',
    useAppStore.getState().chatThreads[ThreadIdSchema.parse('branch-2')]!.snapshot!.messages
      .length === 2,
  );
  check(
    'fork does not share preview identity',
    !useAppStore.getState().workspaceSession!.tabGroups[0]!.previewTabId,
  );
  const active = ThreadIdSchema.parse('branch-2');
  useAppStore.setState((state) => ({
    chatThreads: {
      ...state.chatThreads,
      [active]: {
        ...state.chatThreads[active]!,
        snapshot: {
          ...state.chatThreads[active]!.snapshot!,
          thread: {
            ...state.chatThreads[active]!.snapshot!.thread,
            status: 'running',
            activeTurnId: 'turn' as never,
          },
        },
      },
    },
  }));
  await until(() => !!button('请先停止当前任务'), 'busy action not shown');
  check('running tasks disable message actions', button('请先停止当前任务')!.disabled);
  toast.dismiss();
  useAppStore.setState((state) => ({
    chatThreads: {
      ...state.chatThreads,
      [active]: { ...state.chatThreads[active]!, error: 'Composer operation failed' },
    },
  }));
  await until(
    () =>
      [...document.querySelectorAll('[data-sonner-toast]')].some((item) =>
        item.textContent?.includes('Composer operation failed'),
      ),
    'operation error toast did not appear',
  );
  check(
    'operation errors stay out of the Composer',
    !document
      .querySelector('[data-slot="chat-composer-shell"]')
      ?.textContent?.includes('Composer operation failed'),
  );
  const errorToast = [...document.querySelectorAll('[data-sonner-toast]')].find((item) =>
    item.textContent?.includes('Composer operation failed'),
  )!;
  useAppStore.setState((state) => ({
    chatThreads: {
      ...state.chatThreads,
      [active]: { ...state.chatThreads[active]!, expandedItems: ['unrelated-update'] },
    },
  }));
  await wait(100);
  check(
    'unrelated updates do not repeat the operation toast',
    [...document.querySelectorAll('[data-sonner-toast]')].filter((item) =>
      item.textContent?.includes('Composer operation failed'),
    ).length === 1 && errorToast.isConnected,
  );
  toast.dismiss();
  await until(
    () => !document.querySelector('[data-sonner-toast]'),
    'old notifications did not dismiss',
  );
  const composerInput = host.querySelector<HTMLElement>('[contenteditable="true"]')!;
  check('ordinary Composer remains available after an operation error', !!composerInput);
  const invalidPaste = new DataTransfer();
  for (let index = 0; index < 9; index++)
    invalidPaste.items.add(new File(['image'], `limit-${index}.png`, { type: 'image/png' }));
  composerInput.dispatchEvent(
    new ClipboardEvent('paste', {
      clipboardData: invalidPaste,
      bubbles: true,
      cancelable: true,
    }),
  );
  await until(
    () => !!document.querySelector('[data-sonner-toast][data-type="error"]'),
    'ordinary Composer attachment error toast did not appear',
  );
  check(
    'ordinary Composer attachment errors do not add an inline alert',
    !host.querySelector('[data-slot="chat-composer-shell"] [role="alert"]'),
  );
  document.querySelector('#report')!.textContent = `PASS ${checks.length}: ${checks.join('; ')}`;
  console.log(`CHAT_BRANCHING:PASS ${checks.length}`);
}
void run().catch((error) => {
  document.querySelector('#report')!.textContent = `FAIL: ${error.stack ?? error}`;
  console.error(`CHAT_BRANCHING:FAIL ${error.stack ?? error}`);
});
