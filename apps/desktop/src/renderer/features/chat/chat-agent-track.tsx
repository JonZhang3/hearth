import { HugeiconsIcon } from '@hugeicons/react';
import {
  Archive01Icon,
  ArrowDown01Icon,
  ArrowRight01Icon,
  CancelCircleIcon,
  EllipsisIcon,
  Task01Icon,
} from '@hugeicons/core-free-icons';
import type { ChatAgentActionInput, ChatAgentDescriptor } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@hearth/ui/components/alert-dialog';
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@hearth/ui/components/collapsible';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@hearth/ui/components/dropdown-menu';
import { Popover, PopoverContent, PopoverTrigger } from '@hearth/ui/components/popover';
import { useEffect, useMemo, useState } from 'react';
import { flushSync } from 'react-dom';
import { useTranslation } from 'react-i18next';
import { ChatAgentAvatar } from './chat-agent-avatar';

const ACTIVE_STATUSES = new Set<ChatAgentDescriptor['status']>(['pending', 'running', 'waiting']);

/** Indents nested managed agents by walking parent links within the visible list. */
function agentDepths(agents: readonly ChatAgentDescriptor[]): Map<string, number> {
  const byId = new Map(agents.map((agent) => [agent.id, agent]));
  return new Map(
    agents.map((agent) => {
      const visited = new Set<string>();
      let parentId = agent.parentAgentId;
      let depth = 0;
      while (parentId && !visited.has(parentId) && depth < 8) {
        visited.add(parentId);
        depth += 1;
        parentId = byId.get(parentId)?.parentAgentId ?? null;
      }
      return [agent.id, depth];
    }),
  );
}

interface ChatAgentTrackProps {
  agents: ChatAgentDescriptor[];
  onOpen(agent: ChatAgentDescriptor): void;
  onAction(agent: ChatAgentDescriptor, action: ChatAgentActionInput['action']): void;
}

function AgentRow({
  agent,
  depth,
  onOpen,
  onAction,
}: {
  agent: ChatAgentDescriptor;
  depth: number;
  onOpen(agent: ChatAgentDescriptor): void;
  onAction(agent: ChatAgentDescriptor, action: ChatAgentActionInput['action']): void;
}) {
  const { t } = useTranslation();
  const active = ACTIVE_STATUSES.has(agent.status);
  return (
    <div className="group flex min-h-11 items-center rounded-md hover:bg-muted/45">
      <button
        type="button"
        className="flex min-w-0 flex-1 items-center gap-2 px-2 py-1.5 text-left outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
        style={{ paddingLeft: `${8 + depth * 14}px` }}
        onClick={() => onOpen(agent)}
      >
        <ChatAgentAvatar agent={agent} />
        <span className="min-w-0 flex-1">
          <span className="block truncate text-[length:var(--ui-font-size)] font-medium">
            {agent.description ?? agent.title}
          </span>
          <span className="block truncate text-xs text-muted-foreground">
            {[agent.subtitle, t(`chat.agents.status.${agent.status}`), agent.progress]
              .filter(Boolean)
              .join(' · ')}
          </span>
        </span>
        <HugeiconsIcon
          icon={ArrowRight01Icon}
          className="size-3.5 shrink-0 text-muted-foreground opacity-0 transition-opacity group-hover:opacity-100"
          aria-hidden="true"
        />
      </button>
      {agent.kind === 'managed' ? (
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button
              variant="ghost"
              size="icon-sm"
              className="mr-1 opacity-70 group-hover:opacity-100"
              aria-label={t('chat.agents.actions')}
            >
              <HugeiconsIcon icon={EllipsisIcon} className="size-4" aria-hidden="true" />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-40">
            {active ? (
              <DropdownMenuItem variant="destructive" onSelect={() => onAction(agent, 'cancel')}>
                <HugeiconsIcon icon={CancelCircleIcon} />
                {t('chat.agents.cancel')}
              </DropdownMenuItem>
            ) : null}
            <DropdownMenuItem onSelect={() => onAction(agent, 'detach')}>
              <HugeiconsIcon icon={ArrowRight01Icon} />
              {t('chat.agents.detach')}
            </DropdownMenuItem>
            <DropdownMenuItem onSelect={() => onAction(agent, 'archive')}>
              <HugeiconsIcon icon={Archive01Icon} />
              {t('chat.agents.archive')}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      ) : null}
    </div>
  );
}

/** Presents child work in a compact popover above the Composer. */
export function ChatAgentTrack({ agents, onOpen, onAction }: ChatAgentTrackProps) {
  const { t } = useTranslation();
  const [popoverOpen, setPopoverOpen] = useState(false);
  const [finishedOpen, setFinishedOpen] = useState(false);
  const [confirmation, setConfirmation] = useState<{
    agent: ChatAgentDescriptor;
    action: 'detach' | 'archive';
  }>();
  const [hiddenProviderAgents, setHiddenProviderAgents] = useState<Set<string>>(() => new Set());
  const depths = useMemo(() => agentDepths(agents), [agents]);

  useEffect(() => {
    const activeIds = new Set(
      agents.filter((agent) => ACTIVE_STATUSES.has(agent.status)).map((agent) => agent.id),
    );
    setHiddenProviderAgents((current) => {
      if (![...current].some((id) => activeIds.has(id))) return current;
      return new Set([...current].filter((id) => !activeIds.has(id)));
    });
  }, [agents]);

  const visible = agents.filter(
    (agent) => ACTIVE_STATUSES.has(agent.status) || !hiddenProviderAgents.has(agent.id),
  );
  const active = visible.filter((agent) => ACTIVE_STATUSES.has(agent.status));
  const finished = visible.filter((agent) => !ACTIVE_STATUSES.has(agent.status));
  if (!visible.length) return null;

  const clearFinished = () => {
    const providerIds = finished
      .filter((agent) => agent.kind === 'provider')
      .map((agent) => agent.id);
    if (providerIds.length)
      setHiddenProviderAgents((current) => new Set([...current, ...providerIds]));
    for (const agent of finished) {
      if (agent.kind === 'managed') onAction(agent, 'archive');
    }
  };

  const openAgent = (agent: ChatAgentDescriptor) => {
    flushSync(() => setPopoverOpen(false));
    onOpen(agent);
  };

  const requestAction = (agent: ChatAgentDescriptor, action: ChatAgentActionInput['action']) => {
    if (action === 'cancel') {
      onAction(agent, action);
      return;
    }
    flushSync(() => setPopoverOpen(false));
    setConfirmation({ agent, action });
  };

  const confirmAction = () => {
    if (!confirmation) return;
    onAction(confirmation.agent, confirmation.action);
    setConfirmation(undefined);
  };

  const confirmationRunning = confirmation ? ACTIVE_STATUSES.has(confirmation.agent.status) : false;

  return (
    <>
      <Popover open={popoverOpen} onOpenChange={setPopoverOpen}>
        <PopoverTrigger asChild>
          <button
            type="button"
            className="mb-2 inline-flex h-8 max-w-full items-center gap-2 rounded-full border border-border/70 bg-background/95 px-3 text-[length:var(--ui-font-size)] shadow-sm outline-none transition-colors hover:bg-muted/45 focus-visible:ring-2 focus-visible:ring-ring/50"
          >
            <HugeiconsIcon icon={Task01Icon} className="size-4 text-muted-foreground" />
            <span className="font-medium">{t('chat.agents.title')}</span>
            <span className="text-muted-foreground">
              {active.length
                ? t('chat.agents.activeCount', { count: active.length })
                : t('chat.agents.finishedCount', { count: finished.length })}
            </span>
            <HugeiconsIcon icon={ArrowDown01Icon} className="size-3.5 text-muted-foreground" />
          </button>
        </PopoverTrigger>
        <PopoverContent
          align="start"
          side="top"
          sideOffset={8}
          className="w-[min(28rem,calc(100vw-2rem))] gap-0 p-1.5 duration-200 data-closed:duration-100 motion-reduce:animate-none motion-reduce:duration-0"
        >
          <div className="flex items-center justify-between px-2 py-1.5">
            <span className="text-sm font-medium">{t('chat.agents.title')}</span>
            {finished.length ? (
              <Button
                variant="ghost"
                size="sm"
                className="h-7 px-2 text-xs"
                onClick={clearFinished}
              >
                {t('chat.agents.clearFinished')}
              </Button>
            ) : null}
          </div>
          {active.map((agent) => (
            <AgentRow
              key={`${agent.kind}:${agent.id}`}
              agent={agent}
              depth={depths.get(agent.id) ?? 0}
              onOpen={openAgent}
              onAction={requestAction}
            />
          ))}
          {finished.length ? (
            <Collapsible open={finishedOpen} onOpenChange={setFinishedOpen}>
              <CollapsibleTrigger asChild>
                <button
                  type="button"
                  className="flex h-8 w-full items-center gap-2 rounded-md px-2 text-xs font-medium text-muted-foreground outline-none hover:bg-muted/45 focus-visible:ring-2 focus-visible:ring-ring/50"
                >
                  <HugeiconsIcon
                    icon={finishedOpen ? ArrowDown01Icon : ArrowRight01Icon}
                    className="size-3.5"
                  />
                  {t('chat.agents.finishedCount', { count: finished.length })}
                </button>
              </CollapsibleTrigger>
              <CollapsibleContent>
                {finished.map((agent) => (
                  <AgentRow
                    key={`${agent.kind}:${agent.id}`}
                    agent={agent}
                    depth={depths.get(agent.id) ?? 0}
                    onOpen={openAgent}
                    onAction={requestAction}
                  />
                ))}
              </CollapsibleContent>
            </Collapsible>
          ) : null}
        </PopoverContent>
      </Popover>
      <AlertDialog
        open={Boolean(confirmation)}
        onOpenChange={(open) => {
          if (!open) setConfirmation(undefined);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {confirmation?.action === 'detach'
                ? t('chat.agents.detachTitle')
                : t(
                    confirmationRunning
                      ? 'chat.agents.archiveRunningTitle'
                      : 'chat.agents.archiveTitle',
                  )}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {confirmation?.action === 'detach'
                ? t('chat.agents.detachDescription', { name: confirmation.agent.title })
                : t(
                    confirmationRunning
                      ? 'chat.agents.archiveRunningDescription'
                      : 'chat.agents.archiveDescription',
                    { name: confirmation?.agent.title },
                  )}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant={confirmation?.action === 'archive' ? 'destructive' : 'default'}
              onClick={confirmAction}
            >
              {t(confirmation?.action === 'detach' ? 'chat.agents.detach' : 'chat.agents.archive')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}
