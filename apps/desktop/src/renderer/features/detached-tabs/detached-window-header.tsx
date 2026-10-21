import { observeHeaderRegions } from './observe-header-regions';
import { useLayoutEffect, useRef } from 'react';
import { useTranslation } from 'react-i18next';
import { HugeiconsIcon } from '@hugeicons/react';
import { WindowAttachIcon } from '../../components/app-icons';
import { Cancel01Icon, MinusSignIcon } from '@hugeicons/core-free-icons';
import type { DetachedTabTarget, WorkspaceTab } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { toast } from '@hearth/ui/components/sonner';
import { useAppStore } from '../../store/app-store';
import { ChatProviderTabIcon, TerminalAgentTabIcon } from '../shell/workspace-agent-tab-icon';
import { workspaceDisplayName } from '../workspace/workspace-title';

/** Matches the workbench's titlebar height while keeping native dragging outside interactive controls. */
export function DetachedWindowHeader({
  title,
  target,
  tab,
}: {
  title: string;
  target: DetachedTabTarget;
  tab?: WorkspaceTab;
}) {
  const header = useRef<HTMLElement>(null);
  const { t } = useTranslation();
  const mac = window.hearth.getPlatform() === 'darwin';
  useLayoutEffect(() => {
    const element = header.current;
    if (window.hearth.getPlatform() === 'linux' || !element) return;
    return observeHeaderRegions(element, (regions) => {
      void window.hearth.detachedTabs
        .setHeaderRegions(target, regions)
        .catch((error) => toast.error(String(error)));
    });
  }, [mac, target.workspaceId, target.tabId, target.generation]);
  const projects = useAppStore((model) => model.projects);
  const project = projects.find((entry) =>
    entry.workspaces.some((workspace) => workspace.id === target.workspaceId),
  );
  const workspace = project?.workspaces.find((entry) => entry.id === target.workspaceId);
  const subtitle =
    project && workspace
      ? `${project.project.name} · ${workspaceDisplayName(workspace)}`
      : undefined;
  const control = (action: 'close' | 'minimize' | 'toggle-width') =>
    void window.hearth.detachedTabs
      .control(target, action)
      .catch((error) => toast.error(String(error)));
  return (
    <header
      ref={header}
      data-detached-window-header
      className="window-drag-region bg-canvas flex h-13 shrink-0 items-center gap-3 px-4 select-none"
    >
      {mac ? (
        <div aria-hidden="true" data-native-window-controls className="w-16 shrink-0" />
      ) : (
        <div className="window-no-drag flex shrink-0 items-center gap-2">
          <Button
            data-action="close"
            variant="ghost"
            size="icon-sm"
            aria-label={t('detached.closeWindow')}
            onClick={() => control('close')}
          >
            <HugeiconsIcon icon={Cancel01Icon} />
          </Button>
          <Button
            data-action="minimize"
            variant="ghost"
            size="icon-sm"
            aria-label={t('detached.minimizeWindow')}
            onClick={() => control('minimize')}
          >
            <HugeiconsIcon icon={MinusSignIcon} />
          </Button>
        </div>
      )}
      <div className="pointer-events-none flex min-w-0 flex-1 items-center gap-2.5">
        <span
          data-detached-tab-icon
          aria-hidden="true"
          className="grid size-5 shrink-0 place-items-center text-muted-foreground"
        >
          {tab?.kind === 'chat' && tab.status === 'ready' ? (
            <ChatProviderTabIcon tab={tab} />
          ) : null}
          {tab?.kind === 'terminal' && !('status' in tab) ? (
            <TerminalAgentTabIcon tab={tab} />
          ) : null}
        </span>
        <div className="flex min-w-0 flex-1 flex-col leading-tight">
          <span className="truncate text-foreground">{title}</span>
          {subtitle ? (
            <span data-detached-window-subtitle className="truncate text-muted-foreground">
              {subtitle}
            </span>
          ) : null}
        </div>
      </div>
      <Tooltip>
        <TooltipTrigger asChild>
          <Button
            data-detached-return
            className="window-no-drag text-muted-foreground"
            variant="ghost"
            size="icon-sm"
            aria-label={t('detached.returnToMain')}
            onClick={() =>
              void window.hearth.detachedTabs
                .restore(target, true)
                .catch((error) => toast.error(String(error)))
            }
          >
            <HugeiconsIcon icon={WindowAttachIcon} />
          </Button>
        </TooltipTrigger>
        <TooltipContent>{t('detached.returnToMain')}</TooltipContent>
      </Tooltip>
    </header>
  );
}
