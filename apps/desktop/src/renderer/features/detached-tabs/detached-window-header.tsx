import { ChatDetailsHeaderSlot } from '../chat/chat-details-header';
import { observeHeaderRegions } from './observe-header-regions';
import { useLayoutEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { HugeiconsIcon } from '@hugeicons/react';
import { WindowAttachIcon } from '../../components/app-icons';
import { Cancel01Icon, MinusSignIcon, ArrowLeftRightIcon } from '@hugeicons/core-free-icons';
import { cn } from '@hearth/ui/lib/utils';
import { useWindowsHeader } from '../shell/windows-header';
import type { DetachedTabTarget, WorkspaceTab } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { toast } from '@hearth/ui/components/toast';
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
  const windows = window.hearth.getPlatform() === 'win32';
  const [maximized, setMaximized] = useState(false);
  useWindowsHeader(header);
  useLayoutEffect(() => {
    const host = header.current?.ownerDocument.defaultView;
    if (!windows || !host) return;
    let disposed = false;
    const update = () => {
      void window.hearth.system
        .getWindowsDetachedMaximized(target)
        .then((value) => {
          if (!disposed) setMaximized(value);
        })
        .catch((error) => {
          if (!disposed) toast.error(String(error));
        });
    };
    host.addEventListener('resize', update);
    update();
    return () => {
      disposed = true;
      host.removeEventListener('resize', update);
    };
  }, [windows, target.workspaceId, target.tabId, target.generation]);
  useLayoutEffect(() => {
    const element = header.current;
    if (!mac || !element) return;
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
      className={cn(
        'window-drag-region bg-canvas text-foreground h-13 shrink-0 select-none',
        windows && 'windows-header',
      )}
    >
      <div
        className={cn(
          'flex h-full min-w-0 items-center gap-3 px-4',
          windows && 'windows-header-safe-area',
        )}
      >
        {mac ? (
          <div aria-hidden="true" data-native-window-controls className="w-16 shrink-0" />
        ) : !windows ? (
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
        ) : null}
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
        {tab?.kind === 'chat' && tab.status === 'ready' ? (
          <ChatDetailsHeaderSlot workspaceId={target.workspaceId} tabId={tab.id} />
        ) : null}
        {windows ? (
          <Tooltip>
            <TooltipTrigger asChild>
              <Button
                data-detached-toggle-width
                className="window-no-drag shrink-0 text-muted-foreground"
                variant="ghost"
                size="icon-sm"
                disabled={maximized}
                aria-label={t('windowHeader.toggleWidth')}
                onClick={() => control('toggle-width')}
              >
                <HugeiconsIcon icon={ArrowLeftRightIcon} />
              </Button>
            </TooltipTrigger>
            <TooltipContent>{t('windowHeader.toggleWidth')}</TooltipContent>
          </Tooltip>
        ) : null}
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
      </div>
    </header>
  );
}
