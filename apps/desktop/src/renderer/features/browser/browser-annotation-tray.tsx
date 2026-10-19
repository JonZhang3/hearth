import { userErrorMessage } from '../../user-error-message';
import {
  ArrowUpRight01Icon,
  Cancel01Icon,
  CursorPointer01Icon,
  Delete02Icon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { TerminalTabSchema, type TerminalTab, type WorkspaceId } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { CopyFeedbackButton } from '../../components/copy-feedback-button';
import { toast } from '@hearth/ui/components/sonner';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useAppStore } from '../../store/app-store';
import { appendBrowserAnnotationsToChatDraft } from './browser-annotation-chat-draft';
import { formatBrowserAnnotationsForAgent } from './browser-annotation-context';
import { useBrowserWorkspaceState, type PendingBrowserAnnotation } from './browser-workspace-state';

const EMPTY_PENDING_ANNOTATIONS: readonly PendingBrowserAnnotation[] = Object.freeze([]);
const annotationWithSourceTab = (entry: PendingBrowserAnnotation) => ({
  ...entry.annotation,
  sourceTabId: entry.annotation.sourceTabId ?? entry.tabId,
});

/** Shows queued Browser feedback and delivers selected annotations to the active agent surface. */
export function BrowserAnnotationTray({ workspaceId }: { workspaceId: WorkspaceId }) {
  const entries = useBrowserWorkspaceState(
    (state) => state.pendingByWorkspace[workspaceId] ?? EMPTY_PENDING_ANNOTATIONS,
  );
  const screenshot = useBrowserWorkspaceState((state) => state.screenshotByWorkspace[workspaceId]);
  const [busy, setBusy] = useState(false);
  const { t } = useTranslation();
  useEffect(() => {
    if (!screenshot) return;
    const timer = window.setTimeout(
      () => useBrowserWorkspaceState.getState().clearScreenshot(workspaceId, screenshot.id),
      3_000,
    );
    return () => window.clearTimeout(timer);
  }, [screenshot, workspaceId]);
  if (!entries.length && !screenshot) return null;
  const remove = (entry: PendingBrowserAnnotation) => {
    useBrowserWorkspaceState.getState().removePending(workspaceId, entry.id);
    void window.hearth.browser.removeAnnotationMarker(entry.tabId, entry.id).catch(() => undefined);
  };
  const copy = (selection: readonly PendingBrowserAnnotation[]) =>
    window.hearth.clipboard.writeText(
      formatBrowserAnnotationsForAgent(selection.map((entry) => entry.annotation)),
    );
  const onCopyError = (error: unknown) =>
    toast.error(t('browser.annotationCopyFailed'), {
      description: userErrorMessage(error),
    });
  const removeAll = () => {
    if (busy) return;
    const state = useBrowserWorkspaceState.getState();
    const pending = [...(state.pendingByWorkspace[workspaceId] ?? [])];
    state.clearPending(workspaceId);
    for (const entry of pending)
      void window.hearth.browser
        .removeAnnotationMarker(entry.tabId, entry.id)
        .catch(() => undefined);
  };
  const fillTerminal = async (
    active: TerminalTab,
    sending: readonly PendingBrowserAnnotation[],
  ) => {
    if (sending.some((entry) => !entry.annotation.screenshot))
      throw new Error(t('browser.annotationScreenshotRequired'));
    const sessions = await window.hearth.terminal.list({ workspaceId, tabId: active.id });
    const terminal = sessions.sessions.find(
      (item) => item.paneId === active.activePaneId && item.state === 'running',
    );
    if (!terminal) throw new Error(t('browser.annotationNoActiveAgent'));
    const prompt = formatBrowserAnnotationsForAgent(
      sending.map(annotationWithSourceTab),
      (index) => `[[SCREENSHOT_${index + 1}]]`,
    );
    const terminalPrompt = `${prompt}\n\nInspect the screenshot files listed above before making changes.`;
    const result = await window.hearth.terminal.stageAnnotationDraft({
      workspaceId,
      tabId: active.id,
      paneId: active.activePaneId,
      sessionId: terminal.id,
      prompt: terminalPrompt,
      screenshots: sending.map((entry) => entry.annotation.screenshot!.dataUrl),
    });
    if (!result.accepted) throw new Error(t('browser.annotationSendFailed'));
  };
  const addSingle = async (entry: PendingBrowserAnnotation) => {
    if (busy) return;
    const session = useAppStore.getState().workspaceSession;
    if (!session || session.workspaceId !== workspaceId) return;
    const active = session.tabs.find((tab) => tab.id === session.activeTabId);
    if (!active || (active.kind !== 'chat' && active.kind !== 'terminal')) return;
    const chatTab = active.kind === 'chat' && active.status === 'ready' ? active : null;
    if (active.kind === 'chat' && !chatTab) return;
    setBusy(true);
    try {
      if (chatTab) {
        await appendBrowserAnnotationsToChatDraft(
          [annotationWithSourceTab(entry)],
          chatTab.threadId,
        );
      } else await fillTerminal(TerminalTabSchema.parse(active), [entry]);
      remove(entry);
      toast.success(
        t(chatTab ? 'browser.annotationsAddedToChat' : 'browser.annotationsFilledTerminal'),
      );
    } catch (error) {
      toast.error(t('browser.annotationSendFailed'), {
        description:
          error instanceof Error
            ? error.message === 'CHAT_IMAGE_LIMIT'
              ? t('chatComposer.imageLimit')
              : userErrorMessage(error)
            : undefined,
      });
    } finally {
      setBusy(false);
    }
  };
  const sendAll = async () => {
    if (busy || !entries.length) return;
    const session = useAppStore.getState().workspaceSession;
    const active =
      session?.workspaceId === workspaceId
        ? session.tabs.find((tab) => tab.id === session.activeTabId)
        : undefined;
    if (!active || (active.kind !== 'chat' && active.kind !== 'terminal')) {
      toast.error(t('browser.annotationNoActiveAgent'));
      return;
    }
    const sending = [...entries];
    setBusy(true);
    try {
      if (active.kind === 'chat') {
        if (active.status !== 'ready') throw new Error(t('browser.annotationNoActiveAgent'));
        await appendBrowserAnnotationsToChatDraft(
          sending.map(annotationWithSourceTab),
          active.threadId,
        );
      } else await fillTerminal(TerminalTabSchema.parse(active), sending);
      sending.forEach(remove);
      toast.success(
        active.kind === 'chat'
          ? t('browser.annotationsAddedToChat')
          : t('browser.annotationsFilledTerminal'),
      );
    } catch (error) {
      toast.error(t('browser.annotationSendFailed'), {
        description:
          error instanceof Error
            ? error.message === 'CHAT_IMAGE_LIMIT'
              ? t('chatComposer.imageLimit')
              : userErrorMessage(error)
            : undefined,
      });
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="pointer-events-none fixed right-4 bottom-4 z-50 flex max-h-[min(560px,calc(100vh-32px))] w-80 flex-col items-stretch gap-2">
      {entries.length ? (
        <aside
          aria-label={t('browser.pendingAnnotations')}
          className="pointer-events-auto flex min-h-0 flex-col overflow-hidden rounded-xl border bg-popover text-popover-foreground shadow-overlay"
        >
          <div className="flex min-h-9 shrink-0 items-center gap-1 border-b px-3 text-xs font-medium">
            <span className="min-w-0 flex-1 truncate tabular-nums">
              {t('browser.pendingAnnotations')} · {entries.length}
            </span>
            <Tooltip>
              <TooltipTrigger asChild>
                <CopyFeedbackButton
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  disabled={busy}
                  aria-label={t('browser.copyAllAnnotations')}
                  onCopy={() => copy(entries)}
                  onCopyError={onCopyError}
                />
              </TooltipTrigger>
              <TooltipContent>{t('browser.copyAllAnnotations')}</TooltipContent>
            </Tooltip>
            <Tooltip>
              <TooltipTrigger asChild>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  disabled={busy}
                  aria-label={t('browser.sendAllAnnotations')}
                  onClick={() => void sendAll()}
                >
                  <HugeiconsIcon icon={ArrowUpRight01Icon} />
                </Button>
              </TooltipTrigger>
              <TooltipContent>{t('browser.sendAllAnnotations')}</TooltipContent>
            </Tooltip>
            <Tooltip>
              <TooltipTrigger asChild>
                <Button
                  type="button"
                  variant="destructive-ghost"
                  size="icon-xs"
                  disabled={busy}
                  aria-label={t('browser.deleteAllAnnotations')}
                  onClick={removeAll}
                >
                  <HugeiconsIcon icon={Delete02Icon} />
                </Button>
              </TooltipTrigger>
              <TooltipContent>{t('browser.deleteAllAnnotations')}</TooltipContent>
            </Tooltip>
          </div>
          <div className="app-scrollbar overflow-auto p-2">
            {entries.map((entry) => (
              <div
                key={entry.id}
                className="group flex items-center gap-2 rounded-lg p-1.5 hover:bg-state-hover"
              >
                <Button
                  type="button"
                  variant="ghost"
                  className="h-auto min-w-0 flex-1 justify-start gap-2 px-0 py-0 text-left"
                  aria-label={t('browser.sendAnnotationToAgent')}
                  disabled={busy}
                  onClick={() => void addSingle(entry)}
                >
                  {entry.annotation.screenshot ? (
                    <img
                      src={entry.annotation.screenshot.dataUrl}
                      alt=""
                      className="size-12 shrink-0 rounded-md border object-cover"
                    />
                  ) : (
                    <span className="grid size-12 shrink-0 place-items-center rounded-md border bg-muted">
                      <HugeiconsIcon icon={CursorPointer01Icon} className="size-4" />
                    </span>
                  )}
                  <span className="min-w-0 flex-1 px-2 py-1">
                    <span className="block max-w-full truncate text-xs font-medium">
                      {entry.annotation.comment || entry.tabTitle}
                    </span>
                    <span className="ui-font-micro block max-w-full truncate font-mono text-muted-foreground">
                      {entry.annotation.elements[0]?.selector ?? entry.annotation.pageUrl}
                    </span>
                  </span>
                </Button>
                <CopyFeedbackButton
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  aria-label={t('browser.copyAnnotation')}
                  disabled={busy}
                  onCopy={() => copy([entry])}
                  onCopyError={onCopyError}
                />
                <Button
                  type="button"
                  variant="destructive-ghost"
                  size="icon-xs"
                  aria-label={t('chatComposer.remove')}
                  disabled={busy}
                  onClick={() => remove(entry)}
                >
                  <HugeiconsIcon icon={Delete02Icon} />
                </Button>
              </div>
            ))}
          </div>
        </aside>
      ) : null}
      {screenshot ? (
        <div
          role="status"
          className="pointer-events-auto flex items-center gap-2 rounded-xl border bg-popover p-2 text-popover-foreground shadow-overlay"
        >
          <img
            src={screenshot.dataUrl}
            alt=""
            className="h-16 w-24 shrink-0 rounded-md border object-cover"
          />
          <span className="min-w-0 flex-1 text-xs">{t('browser.screenshotCopied')}</span>
          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            aria-label={t('chatComposer.remove')}
            onClick={() =>
              useBrowserWorkspaceState.getState().clearScreenshot(workspaceId, screenshot.id)
            }
          >
            <HugeiconsIcon icon={Cancel01Icon} />
          </Button>
        </div>
      ) : null}
    </div>
  );
}
