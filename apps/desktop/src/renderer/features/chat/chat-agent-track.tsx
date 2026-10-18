import { HugeiconsIcon } from '@hugeicons/react';
import {
  Archive01Icon,
  ArrowDown01Icon,
  ArrowRight01Icon,
  CancelCircleIcon,
  EllipsisIcon,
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
import { useMemo, useRef, useState } from 'react';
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

interface ChatAgentListProps {
  /** Historical execution snapshots cannot control a live agent. */
  readOnly?: boolean;
  agents: ChatAgentDescriptor[];
  currentAgents?: ChatAgentDescriptor[];
  onOpen(agent: ChatAgentDescriptor): void;
  onAction(agent: ChatAgentDescriptor, action: ChatAgentActionInput['action']): void;
}

function AgentRow({
  agent,
  depth,
  currentAgent,
  readOnly = false,
  label,
  onOpen,
  onAction,
}: {
  agent: ChatAgentDescriptor;
  depth: number;
  currentAgent?: ChatAgentDescriptor;
  readOnly?: boolean;
  label?: string;
  onOpen(agent: ChatAgentDescriptor): void;
  onAction(agent: ChatAgentDescriptor, action: ChatAgentActionInput['action']): void;
}) {
  const { t } = useTranslation();
  const active = currentAgent && ACTIVE_STATUSES.has(currentAgent.status);
  return (
    <div className="group flex min-h-11 items-center rounded-md hover:bg-state-hover">
      <button
        type="button"
        className="flex min-w-0 flex-1 items-center gap-2 px-2 py-1.5 text-left outline-none focus-visible:ring-(length:--focus-ring-width) focus-visible:ring-ring/70"
        style={{ paddingLeft: `${8 + depth * 14}px` }}
        disabled={readOnly}
        onClick={() => onOpen(agent)}
      >
        <ChatAgentAvatar agent={agent} />
        <span className="min-w-0 flex-1">
          <span className="block truncate text-[length:var(--ui-font-size)] font-medium">
            {label ? <span className="mr-2 font-normal text-muted-foreground">{label}</span> : null}
            {agent.title}
          </span>
          <span className="block truncate text-xs text-muted-foreground">
            {[agent.subtitle, t(`chat.agents.status.${agent.status}`), agent.progress]
              .filter(Boolean)
              .join(' · ')}
          </span>
        </span>
        <HugeiconsIcon
          icon={ArrowRight01Icon}
          className={
            readOnly
              ? 'hidden'
              : 'size-3.5 shrink-0 text-muted-foreground opacity-0 transition-opacity group-hover:opacity-100'
          }
          aria-hidden="true"
        />
      </button>
      {!readOnly && currentAgent?.kind === 'managed' ? (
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
              <DropdownMenuItem
                variant="destructive"
                onSelect={() => onAction(currentAgent, 'cancel')}
              >
                <HugeiconsIcon icon={CancelCircleIcon} />
                {t('chat.agents.cancel')}
              </DropdownMenuItem>
            ) : null}
            <DropdownMenuItem onSelect={() => onAction(currentAgent, 'detach')}>
              <HugeiconsIcon icon={ArrowRight01Icon} />
              {t('chat.agents.detach')}
            </DropdownMenuItem>
            <DropdownMenuItem onSelect={() => onAction(currentAgent, 'archive')}>
              <HugeiconsIcon icon={Archive01Icon} />
              {t('chat.agents.archive')}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      ) : null}
    </div>
  );
}

/** A turn-owned list keeps history visible without a global dismissal state. */
export function ChatAgentList({
  agents,
  currentAgents,
  onOpen,
  onAction,
  label,
  summary = false,
  readOnly = false,
  disclosure,
}: ChatAgentListProps & {
  label?: string;
  summary?: boolean;
  disclosure?: { expanded: boolean; onChange(expanded: boolean, anchor: HTMLElement): void };
}) {
  const { t } = useTranslation();
  const [localOpen, setOpen] = useState(false);
  const open = disclosure?.expanded ?? localOpen;
  const triggerRef = useRef<HTMLButtonElement>(null);
  const [confirmation, setConfirmation] = useState<{
    agent: ChatAgentDescriptor;
    action: 'detach' | 'archive';
  }>();
  const depths = useMemo(() => agentDepths(agents), [agents]);
  const requestAction = (agent: ChatAgentDescriptor, action: ChatAgentActionInput['action']) => {
    if (action === 'cancel') onAction(agent, action);
    else setConfirmation({ agent, action });
  };
  const confirmAction = () => {
    if (confirmation) onAction(confirmation.agent, confirmation.action);
    setConfirmation(undefined);
  };
  const confirmationRunning = confirmation ? ACTIVE_STATUSES.has(confirmation.agent.status) : false;
  const rows = agents.map((agent) => (
    <AgentRow
      key={`${agent.kind}:${agent.id}`}
      agent={agent}
      currentAgent={currentAgents?.find((current) => current.id === agent.id)}
      label={summary ? undefined : label}
      depth={depths.get(agent.id) ?? 0}
      readOnly={readOnly}
      onOpen={onOpen}
      onAction={requestAction}
    />
  ));
  return (
    <>
      {summary ? (
        <Collapsible
          open={open}
          onOpenChange={(expanded) => {
            if (disclosure && triggerRef.current) disclosure.onChange(expanded, triggerRef.current);
            else setOpen(expanded);
          }}
        >
          <CollapsibleTrigger asChild>
            <button
              ref={triggerRef}
              type="button"
              className="flex items-center gap-2 py-2 text-[length:var(--ui-font-size)] text-muted-foreground"
            >
              <HugeiconsIcon icon={open ? ArrowDown01Icon : ArrowRight01Icon} className="size-4" />
              {t('chat.agents.title')} · {agents.length}
            </button>
          </CollapsibleTrigger>
          <CollapsibleContent>{rows}</CollapsibleContent>
        </Collapsible>
      ) : (
        <div>{rows}</div>
      )}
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
