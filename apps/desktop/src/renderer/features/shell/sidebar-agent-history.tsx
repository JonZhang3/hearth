import {
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
  type RefObject,
} from 'react';
import { useTranslation } from 'react-i18next';
import { useReducedMotion } from 'motion/react';
import { HugeiconsIcon } from '@hugeicons/react';
import { ArrowUp01Icon } from '@hugeicons/core-free-icons';
import { Button } from '@hearth/ui/components/button';
import { Spinner } from '@hearth/ui/components/spinner';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import type { Workspace, WorkspaceAgentSummary } from '@hearth/contracts';
import {
  agentNavigation,
  agentKey,
  agentNavigationRows,
  agentNavigationCanExpand,
  INITIAL_AGENT_HISTORY_LIMIT,
  type WorkspaceAgentNavigation,
} from '../../store/agent-navigation';
import { SidebarVirtualList } from './sidebar-virtual-list';
import { useSidebarFx } from './sidebar-fx';

/** Renders paged Chat summaries against the shared Sidebar viewport. */
export function VirtualAgentRows({
  workspace,
  navigation,
  scrollRef,
  renderAgent,
  protectedKey,
}: {
  workspace: Workspace;
  navigation: WorkspaceAgentNavigation;
  scrollRef: RefObject<HTMLDivElement | null>;
  renderAgent(summary: WorkspaceAgentSummary, compact: boolean): ReactNode;
  protectedKey?: string;
}) {
  const { t } = useTranslation();
  const reducedMotion = useReducedMotion();
  const [footerAction, setFooterAction] = useState<'expand' | 'retry'>();
  const footerLoading = footerAction !== undefined;
  const footerRef = useRef<HTMLDivElement>(null);
  const listRef = useRef<HTMLDivElement>(null);
  const restoreAfterCollapse = useRef<{ focus: boolean } | undefined>(undefined);
  const pendingFooterFocus = useRef(false);
  const canExpand = agentNavigationCanExpand(navigation);
  const canCollapse = navigation.visibleCount > INITIAL_AGENT_HISTORY_LIMIT;
  useLayoutEffect(() => {
    if (!restoreAfterCollapse.current) return;
    const { focus } = restoreAfterCollapse.current;
    restoreAfterCollapse.current = undefined;
    const frame = requestAnimationFrame(() => {
      const footer = footerRef.current;
      const scroll = scrollRef.current;
      if (!footer || !scroll) return;
      if (focus) {
        const button = footer.querySelector<HTMLButtonElement>('button:not(:disabled)');
        pendingFooterFocus.current = !button;
        (button ?? footer).focus({ preventScroll: true });
      }
      const bounds = footer.getBoundingClientRect();
      const viewport = scroll.getBoundingClientRect();
      if (bounds.bottom > viewport.bottom) scroll.scrollTop += bounds.bottom - viewport.bottom;
      else if (bounds.top < viewport.top) scroll.scrollTop += bounds.top - viewport.top;
    });
    return () => cancelAnimationFrame(frame);
  }, [navigation.visibleCount, scrollRef]);
  useLayoutEffect(() => {
    if (navigation.loading || footerLoading || !pendingFooterFocus.current) return;
    pendingFooterFocus.current = false;
    const footer = footerRef.current;
    // Restore the action only while focus is still on our fallback, never after the user leaves it.
    if (footer && footer.ownerDocument.activeElement === footer)
      footer
        .querySelector<HTMLButtonElement>('button:not(:disabled)')
        ?.focus({ preventScroll: true });
  }, [navigation.loading, footerLoading]);
  const layoutAnimating = useSidebarFx((state) => state.layoutAnimating);
  const reservedSlots = useSidebarFx((state) => state.slots);
  const rows = useMemo(
    () => agentNavigationRows(navigation),
    [
      navigation.active,
      navigation.items,
      navigation.loaded,
      navigation.visibleCount,
      navigation.nextCursor,
      navigation.error,
      navigation.pendingHistoryCount,
    ],
  );
  useEffect(() => {
    if (!navigation.loaded && !navigation.loading && !navigation.error)
      void agentNavigation.load(workspace.id);
  }, [workspace.id, navigation.loaded, navigation.loading, navigation.error]);
  return (
    <div ref={listRef} className="mt-0.5 min-w-0 pb-1.5">
      <SidebarVirtualList
        rows={rows}
        empty={
          <div
            role="status"
            className="mx-4 flex min-h-8 items-center justify-center gap-2 px-3 py-2 text-center text-[calc(var(--ui-font-size)-2px)] font-normal text-muted-foreground"
          >
            {navigation.loading && <Spinner className="size-3.5 shrink-0" />}
            {navigation.loading ? t('navigation.loadingAgents') : t('navigation.noAgents')}
          </div>
        }
        scrollRef={scrollRef}
        getKey={(row) => row.key}
        estimateSize={() => 28}
        gap={2}
        protectedKeys={protectedKey ? [protectedKey, 'history-footer'] : ['history-footer']}
        animateLayout={layoutAnimating && !reducedMotion}
        reservedSlots={reservedSlots}
        canYieldToReservedSlot={(row) =>
          !row.footer &&
          row.key !== protectedKey &&
          (!row.summary ||
            (row.summary.kind === 'chat' &&
              !navigation.active.some((item) => agentKey(item) === row.key)))
        }
        renderRow={(row) =>
          row.summary ? (
            <ul>{renderAgent(row.summary, false)}</ul>
          ) : row.footer ? (
            <div
              ref={footerRef}
              role="group"
              aria-label={t('navigation.expandAgents')}
              tabIndex={-1}
              className="mr-1.5 ml-4 flex h-7 items-center justify-between rounded-full focus-ring-inset"
            >
              {canExpand || navigation.error ? (
                <Button
                  variant="ghost"
                  size="sm"
                  // Background reconciliation must not dim or resize the pagination action.
                  className={
                    footerLoading
                      ? 'font-normal'
                      : 'font-normal disabled:pointer-events-auto disabled:opacity-100'
                  }
                  disabled={navigation.loading || footerLoading}
                  onClick={async () => {
                    const action = navigation.error ? 'retry' : 'expand';
                    setFooterAction(action);
                    try {
                      await (action === 'retry'
                        ? agentNavigation.retry(workspace.id)
                        : agentNavigation.expand(workspace.id));
                    } finally {
                      setFooterAction(undefined);
                    }
                  }}
                >
                  {footerLoading ? <Spinner className="size-3.5" /> : null}
                  {footerAction === 'retry' || (!footerAction && navigation.error)
                    ? t('navigation.retryAgents')
                    : t('navigation.expandAgents')}
                </Button>
              ) : (
                <span />
              )}
              {canCollapse ? (
                <Tooltip>
                  <TooltipTrigger asChild>
                    <Button
                      variant="ghost"
                      size="icon-sm"
                      aria-label={t('navigation.collapseAgents')}
                      onClick={() => {
                        restoreAfterCollapse.current = {
                          focus: Boolean(
                            listRef.current?.contains(listRef.current.ownerDocument.activeElement),
                          ),
                        };
                        agentNavigation.collapse(workspace.id);
                      }}
                    >
                      <HugeiconsIcon icon={ArrowUp01Icon} className="size-4" />
                    </Button>
                  </TooltipTrigger>
                  <TooltipContent>{t('navigation.collapseAgents')}</TooltipContent>
                </Tooltip>
              ) : null}
            </div>
          ) : (
            <div aria-hidden className="h-7" />
          )
        }
      />
    </div>
  );
}
