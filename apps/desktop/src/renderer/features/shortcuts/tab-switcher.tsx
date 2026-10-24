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
import { visibleAgentActivity } from '../../store/agent-navigation';
import { AgentActivityIndicator } from '../shell/agent-activity-indicator';
import { ProviderIcon } from '../providers/provider-icons';
import { useDetachedTabs } from '../detached-tabs/detached-tab-state';
import {
  providerDisplayName,
  terminalSessionDisplayTitle,
} from '../providers/provider-presentation';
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
  const receipts = useAppStore((state) => state.agentCompletionReadIds);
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
        className="flex w-[560px] max-w-[calc(100vw-32px)] flex-col overflow-hidden rounded-card border border-edge bg-panel text-[length:var(--ui-font-size)] text-foreground shadow-overlay outline-none motion-safe:animate-in motion-safe:fade-in-0 motion-safe:zoom-in-98 motion-safe:duration-150 motion-safe:ease-standard"
      >
        <div className="flex items-center justify-between px-4 pt-3 pb-1.5 text-[calc(var(--ui-font-size)-1px)] text-muted-foreground">
          <span className="font-medium">{t('tabSwitcher.title')}</span>
          <span className="tabular-nums text-faint-foreground">
            {session.selected + 1} / {session.entries.length}
          </span>
        </div>
        <div className="app-scrollbar flex max-h-[60vh] flex-col gap-0.5 overflow-y-auto px-1.5 pb-1.5">
          {session.entries.map((entry, index) => {
            const tab = entry.tab;
            const selected = session.selected === index;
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
            const activity = summary ? visibleAgentActivity(summary, receipts) : 'idle';
            const providerKind = summary?.providerKind ?? terminal?.agent?.kind;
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
                aria-selected={selected}
                onPointerDown={(event) => event.preventDefault()}
                onClick={() => {
                  void commitTabSwitch(index);
                }}
                className={cn(
                  'flex cursor-default items-center gap-3 rounded-full py-1.5 pr-3 pl-1.5 transition-colors duration-100 ease-standard motion-reduce:transition-none',
                  selected ? 'bg-state-active' : 'hover:bg-state-hover',
                )}
              >
                <span
                  className={cn(
                    'grid size-8 shrink-0 place-items-center rounded-full transition-colors duration-100 ease-standard motion-reduce:transition-none',
                    selected
                      ? 'bg-raised text-foreground shadow-whisper'
                      : 'bg-well text-muted-foreground',
                  )}
                  aria-hidden="true"
                >
                  {providerKind && (tab.kind === 'chat' || tab.kind === 'terminal') ? (
                    <ProviderIcon
                      kind={providerKind}
                      displayName={providerDisplayName(providerKind)}
                      showTitle={false}
                      className="size-4"
                    />
                  ) : (
                    <HugeiconsIcon icon={icon} className="size-4" />
                  )}
                </span>
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-1.5">
                    <span className="truncate">{title}</span>
                    {dirty ? (
                      <span
                        role="img"
                        className="size-1.5 shrink-0 rounded-full bg-muted-foreground"
                        aria-label={t('tabSwitcher.unsaved')}
                      />
                    ) : null}
                  </div>
                  <div className="truncate text-[calc(var(--ui-font-size)-2px)] text-faint-foreground">
                    {entry.projectName} · {entry.workspaceName}
                    {detail ? ` · ${detail}` : ''}
                  </div>
                </div>
                {floating ? (
                  <span className="shrink-0 rounded-full bg-well px-2 py-0.5 text-[calc(var(--ui-font-size)-2px)] text-muted-foreground">
                    {t('tabSwitcher.window')}
                  </span>
                ) : null}
                {activity !== 'idle' ? (
                  <span className="flex size-4 shrink-0 items-center justify-center">
                    <AgentActivityIndicator
                      activity={activity}
                      showLabel={false}
                      tooltip={false}
                      t={t}
                    />
                  </span>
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
