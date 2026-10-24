import { TerminalTabSchema } from '@hearth/contracts';
import { useEffect, useLayoutEffect, useRef } from 'react';
import { createPortal } from 'react-dom';
import { useTranslation } from 'react-i18next';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Chat01Icon,
  ComputerTerminal01Icon,
  Files01Icon,
  Globe02Icon,
} from '@hugeicons/core-free-icons';
import { cn } from '@hearth/ui/lib/utils';
import { useAppStore } from '../../store/app-store';
import { useDetachedTabs } from '../detached-tabs/detached-tab-state';
import { terminalSessionDisplayTitle } from '../providers/provider-presentation';
import { getTabDisplayTitle } from '../workspace/tab-titles';
import { cancelTabSwitch, commitTabSwitch, useTabSwitcher } from './tab-switcher-state';
import { switcherTabKey } from './tab-switcher-model';

/** Renders in the initiating window without creating a second application state tree. */
export function TabSwitcher({ hostWindow }: { hostWindow: Window }) {
  const { t } = useTranslation();
  const current = useTabSwitcher((state) => state.session);
  const session = current?.owner === hostWindow ? current : null;
  const panel = useRef<HTMLDivElement>(null);
  const summaries = useAppStore((state) => state.workspaceAgentSummaries);
  const terminals = useAppStore((state) => state.terminalSessions);
  const copies = useAppStore((state) => state.fileWorkingCopies);
  const detached = useDetachedTabs((state) => state.states);
  useLayoutEffect(() => {
    if (session) panel.current?.focus({ preventScroll: true });
  }, [!!session]);
  useEffect(() => {
    panel.current?.querySelector('[aria-selected="true"]')?.scrollIntoView({ block: 'nearest' });
  }, [session?.selected]);
  if (!session) return null;
  return createPortal(
    <div
      data-tab-switcher
      className="fixed inset-0 z-[100] flex items-start justify-center pt-[12vh]"
      onPointerDown={(event) => {
        if (event.target === event.currentTarget) cancelTabSwitch();
      }}
    >
      <div
        ref={panel}
        tabIndex={-1}
        role="listbox"
        aria-label={t('tabSwitcher.title')}
        aria-activedescendant={`tab-switcher-option-${session.selected}`}
        className="w-[560px] max-w-[calc(100vw-32px)] rounded-card border border-edge bg-panel p-2 text-[length:var(--ui-font-size)] text-foreground shadow-overlay outline-none"
      >
        <div className="px-3 py-2 text-muted-foreground">{t('tabSwitcher.title')}</div>
        <div className="app-scrollbar max-h-[60vh] overflow-y-auto">
          {session.entries.map((entry, index) => {
            const tab = entry.tab;
            const summary = summaries.find(
              (item) => item.workspaceId === entry.workspaceId && item.tabId === tab.id,
            );
            const terminalTab =
              tab.kind === 'terminal' ? TerminalTabSchema.safeParse(tab).data : undefined;
            const terminal = terminalTab
              ? Object.values(terminals).find(
                  (item) => item.tabId === tab.id && item.paneId === terminalTab.activePaneId,
                )
              : undefined;
            const terminalTitle =
              terminal && terminalTab
                ? terminalSessionDisplayTitle(
                    terminal.agent,
                    terminal.terminalTitle,
                    terminalTab.customTitle ?? null,
                  )
                : undefined;
            const title =
              terminalTitle ??
              getTabDisplayTitle(summary ? { ...tab, title: summary.title } : tab, t);
            const detail =
              tab.kind === 'file' && tab.status === 'ready'
                ? (tab.externalPath ?? tab.relativePath)
                : tab.kind === 'git-diff' && tab.status === 'ready'
                  ? tab.source.path
                  : tab.kind === 'browser' && tab.status === 'ready'
                    ? tab.url
                    : '';
            const copy = copies[tab.id];
            const dirty =
              tab.kind === 'file' &&
              tab.status === 'ready' &&
              (copy ? copy.content !== copy.savedContent : tab.dirtyDraftContent !== undefined);
            const floating = detached.some(
              (item) => item.workspaceId === entry.workspaceId && item.tabId === tab.id,
            );
            const icon =
              tab.kind === 'chat'
                ? Chat01Icon
                : tab.kind === 'terminal'
                  ? ComputerTerminal01Icon
                  : tab.kind === 'browser'
                    ? Globe02Icon
                    : Files01Icon;
            return (
              <div
                key={switcherTabKey(entry)}
                id={`tab-switcher-option-${index}`}
                role="option"
                aria-selected={session.selected === index}
                onPointerDown={(event) => event.preventDefault()}
                onClick={() => {
                  void commitTabSwitch(index);
                }}
                className={cn(
                  'flex cursor-default items-center gap-3 rounded-full px-3 py-2',
                  session.selected === index
                    ? 'bg-primary/15 shadow-raised dark:bg-primary/20'
                    : 'hover:bg-state-hover',
                )}
              >
                <HugeiconsIcon
                  icon={icon}
                  className={cn(
                    'size-5 shrink-0',
                    session.selected === index ? 'text-foreground' : 'text-muted-foreground',
                  )}
                  aria-hidden="true"
                />
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-2">
                    <span className="truncate">{title}</span>
                    {dirty ? (
                      <span className="text-muted-foreground" aria-label={t('tabSwitcher.unsaved')}>
                        ●
                      </span>
                    ) : null}
                  </div>
                  <div className="truncate text-muted-foreground">
                    {entry.projectName} · {entry.workspaceName}
                    {detail ? ` · ${detail}` : ''}
                  </div>
                </div>
                {summary ? (
                  <span className="shrink-0 text-muted-foreground">
                    {t(`navigation.agentActivity.${summary.activity}`)}
                  </span>
                ) : null}
                {floating ? (
                  <span className="shrink-0 text-faint-foreground">{t('tabSwitcher.window')}</span>
                ) : null}
              </div>
            );
          })}
        </div>
      </div>
    </div>,
    hostWindow.document.body,
  );
}
