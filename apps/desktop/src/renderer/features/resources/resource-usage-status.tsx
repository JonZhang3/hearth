import './resource-usage-status.css';
import { ArrowDown01Icon, CpuIcon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import type { ResourceSource, ResourceUsage, WorkspaceResourceUsage } from '@hearth/contracts';
import { Alert, AlertDescription } from '@hearth/ui/components/alert';
import { Button } from '@hearth/ui/components/button';
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@hearth/ui/components/collapsible';
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from '@hearth/ui/components/empty';
import {
  Popover,
  PopoverContent,
  PopoverHeader,
  PopoverTitle,
  PopoverTrigger,
} from '@hearth/ui/components/popover';
import { Skeleton } from '@hearth/ui/components/skeleton';
import { cn } from '@hearth/ui/lib/utils';
import { useId, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  formatResourceCpu,
  formatResourceMemory,
  applicationResourceGroups,
  resourceProjects,
  resourceProcessTree,
  totalResourceUsage,
} from './resource-usage-model';
import { useResourceUsage } from './use-resource-usage';

const rowClass = 'grid grid-cols-[minmax(0,1fr)_7ch_7ch_10ch] items-center gap-2';

function Metrics({ usage }: { usage: ResourceUsage }) {
  return (
    <>
      <span className="text-right tabular-nums">{formatResourceCpu(usage.cpu)}</span>
      <span className="text-right tabular-nums">{formatResourceMemory(usage.memory)}</span>
    </>
  );
}

function SourceRows({ source }: { source: ResourceSource }) {
  const { t } = useTranslation();
  const rows = useMemo(() => resourceProcessTree(source.processes), [source.processes]);
  return (
    <Collapsible defaultOpen>
      <CollapsibleTrigger asChild>
        <Button
          variant="ghost"
          className={cn(
            rowClass,
            'h-auto min-h-8 w-full px-2 py-1 text-left [&[data-state=closed]_svg]:-rotate-90',
          )}
        >
          <span className="flex min-w-0 items-center gap-1.5">
            <HugeiconsIcon
              icon={ArrowDown01Icon}
              className="resource-disclosure-chevron"
              aria-hidden="true"
            />
            <span className="truncate" title={source.label}>
              {source.label || t(`resources.kinds.${source.kind}`)}
            </span>
          </span>
          <span
            className="truncate text-right text-muted-foreground"
            title={t(`resources.kinds.${source.kind}`)}
          >
            {t(`resources.kinds.${source.kind}`)}
          </span>
          <Metrics usage={source} />
        </Button>
      </CollapsibleTrigger>
      <CollapsibleContent className="resource-disclosure-content">
        {source.state !== 'ready' ? (
          <p className="px-6 py-2 text-muted-foreground">{t(`resources.${source.state}`)}</p>
        ) : (
          rows.map(({ process, depth }) => (
            <div
              key={process.id}
              className={cn(rowClass, 'min-h-7 px-2 py-1')}
              data-resource-process={process.pid}
            >
              <span
                className="truncate"
                style={{ paddingInlineStart: `${Math.min(depth + 1, 8)}em` }}
                title={process.name}
              >
                {process.name}
              </span>
              <span className="text-right tabular-nums text-muted-foreground">{process.pid}</span>
              <Metrics usage={process} />
            </div>
          ))
        )}
      </CollapsibleContent>
    </Collapsible>
  );
}

function WorkspaceRows({
  workspace,
  current,
}: {
  workspace: WorkspaceResourceUsage;
  current: boolean;
}) {
  const { t } = useTranslation();
  const [expanded, setExpanded] = useState<boolean>();
  return (
    <Collapsible open={expanded ?? current} onOpenChange={setExpanded}>
      <CollapsibleTrigger asChild>
        <Button
          variant="ghost"
          className={cn(
            rowClass,
            'h-auto min-h-8 w-full px-2 py-1 text-left [&[data-state=closed]_svg]:-rotate-90',
          )}
        >
          <span className="flex min-w-0 items-center gap-1.5">
            <HugeiconsIcon
              icon={ArrowDown01Icon}
              className="resource-disclosure-chevron"
              aria-hidden="true"
            />
            <span className="truncate" title={workspace.workspaceName}>
              {workspace.workspaceName}
            </span>
          </span>
          <span className="text-right text-muted-foreground">
            {current ? t('resources.current') : ''}
          </span>
          <Metrics usage={workspace} />
        </Button>
      </CollapsibleTrigger>
      <CollapsibleContent className="resource-disclosure-content pl-3">
        {workspace.sources.length ? (
          workspace.sources.map((source) => <SourceRows key={source.id} source={source} />)
        ) : (
          <p className="px-2 py-2 text-muted-foreground">{t('resources.noProcesses')}</p>
        )}
      </CollapsibleContent>
    </Collapsible>
  );
}

function ApplicationRows({ sources }: { sources: ResourceSource[] }) {
  const { t } = useTranslation();
  const groups = applicationResourceGroups(sources);
  return (
    <Collapsible defaultOpen className="py-1" data-resource-application>
      <CollapsibleTrigger asChild>
        <Button
          variant="ghost"
          className={cn(
            rowClass,
            'h-auto min-h-8 w-full px-2 py-1 text-left [&[data-state=closed]_svg]:-rotate-90',
          )}
        >
          <span className="flex min-w-0 items-center gap-1.5">
            <HugeiconsIcon
              icon={ArrowDown01Icon}
              className="resource-disclosure-chevron"
              aria-hidden="true"
            />
            <span>Hearth</span>
          </span>
          <span />
          <Metrics usage={totalResourceUsage(groups)} />
        </Button>
      </CollapsibleTrigger>
      <CollapsibleContent className="resource-disclosure-content">
        {groups.map((group) => (
          <div
            key={group.kind}
            className={cn(rowClass, 'min-h-8 px-2 py-1')}
            data-resource-category={group.kind}
          >
            <span className="pl-6">{t(`resources.kinds.${group.kind}`)}</span>
            <span />
            <Metrics usage={group} />
          </div>
        ))}
      </CollapsibleContent>
    </Collapsible>
  );
}

/** Application-wide summary with a read-only process inventory grouped by workspace. */
export function ResourceUsageStatus({ workspaceId }: { workspaceId?: string }) {
  const { t } = useTranslation();
  const titleId = useId();
  const [open, setOpen] = useState(false);
  const { snapshot, failed } = useResourceUsage(open);
  const total = snapshot
    ? totalResourceUsage([...snapshot.workspaces, ...snapshot.shared])
    : undefined;
  const status = failed
    ? snapshot?.collectedAt != null
      ? 'stale'
      : 'unavailable'
    : snapshot?.status;
  const projects = useMemo(
    () => resourceProjects(snapshot?.workspaces ?? []),
    [snapshot?.workspaces],
  );

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <Button
          variant="ghost"
          size="sm"
          className="shrink-0 font-normal text-muted-foreground tabular-nums hover:text-muted-foreground aria-expanded:text-muted-foreground"
          aria-label={t('resources.title')}
          data-resource-monitor-trigger
          title={status && status !== 'ready' ? t(`resources.${status}`) : t('resources.title')}
        >
          <HugeiconsIcon icon={CpuIcon} data-icon="inline-start" aria-hidden="true" />
          <span>{formatResourceCpu(total?.cpu)}</span>
          <span aria-hidden="true">·</span>
          <span>{formatResourceMemory(total?.memory)}</span>
          {status && status !== 'ready' ? (
            <span className="text-muted-foreground">{t('resources.attention')}</span>
          ) : null}
        </Button>
      </PopoverTrigger>
      <PopoverContent
        align="end"
        side="top"
        className="max-h-[calc(100vh-48px)] w-[min(480px,calc(100vw-24px))]"
        aria-labelledby={titleId}
        data-resource-monitor
      >
        <PopoverHeader>
          <PopoverTitle id={titleId}>{t('resources.title')}</PopoverTitle>
        </PopoverHeader>
        {status && status !== 'ready' ? (
          <Alert>
            <AlertDescription>{t(`resources.${status}`)}</AlertDescription>
          </Alert>
        ) : null}
        {!snapshot && !failed ? (
          <Skeleton className="h-24 w-full" aria-label={t('resources.loading')} />
        ) : null}
        {snapshot?.collectedAt != null ? (
          <>
            <div className="min-h-0 max-h-[min(60vh,560px)] overflow-auto overscroll-contain">
              <div className="min-w-[380px]">
                <div
                  className={cn(
                    rowClass,
                    'sticky top-0 bg-popover px-2 py-1 text-muted-foreground',
                  )}
                >
                  <span>{t('resources.process')}</span>
                  <span className="text-right">PID</span>
                  <span className="text-right">CPU</span>
                  <span className="text-right">{t('resources.memory')}</span>
                </div>
                {projects.length ? (
                  projects.map(([id, project]) => (
                    <section key={id} className="py-1" aria-label={project.name}>
                      <h3 className="truncate px-2 py-1 font-medium" title={project.name}>
                        {project.name}
                      </h3>
                      {project.workspaces.map((workspace) => (
                        <WorkspaceRows
                          key={`${workspace.workspaceId}:${workspaceId}`}
                          workspace={workspace}
                          current={workspace.workspaceId === workspaceId}
                        />
                      ))}
                    </section>
                  ))
                ) : !snapshot.shared.length ? (
                  <Empty>
                    <EmptyHeader>
                      <EmptyTitle>{t('resources.emptyTitle')}</EmptyTitle>
                      <EmptyDescription>{t('resources.emptyDescription')}</EmptyDescription>
                    </EmptyHeader>
                  </Empty>
                ) : null}
                {snapshot.shared.length ? <ApplicationRows sources={snapshot.shared} /> : null}
              </div>
            </div>
          </>
        ) : null}
      </PopoverContent>
    </Popover>
  );
}
