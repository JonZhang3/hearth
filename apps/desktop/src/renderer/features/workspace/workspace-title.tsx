import { useEffect, useRef, useState, type ReactNode } from 'react';
import { Trans, useTranslation } from 'react-i18next';
import { HugeiconsIcon } from '@hugeicons/react';
import { GitBranchIcon, Tick02Icon } from '@hugeicons/core-free-icons';
import type {
  ProjectIconImage,
  ProjectWithWorkspaces,
  Workspace,
  WorkspaceId,
} from '@hearth/contracts';
import {
  MorphPopover,
  MorphPopoverContent,
  MorphPopoverHighlight,
  MorphPopoverHighlightItem,
  MorphPopoverTrigger,
} from '@hearth/ui/components/motion/popover-morph';
import { cn } from '@hearth/ui/lib/utils';
import { BadgedIcon, sshBadgeTone } from '../../components/badged-icon';
import { ProjectIconView } from '../projects/project-icon';
import { useWorkspaceSshStatus } from './use-workspace-ssh-status';

export function workspaceDisplayName(workspace: Workspace): string {
  return (
    workspace.displayName ??
    workspace.branch ??
    workspace.path
      .replace(/[\\/]+$/, '')
      .split(/[\\/]/)
      .at(-1) ??
    workspace.path
  );
}

export interface WorkspaceTitleProps {
  projects: ProjectWithWorkspaces[];
  project: ProjectWithWorkspaces;
  workspace: Workspace;
  interactive: boolean;
  disabled: boolean;
  disabledReason?: string;
  onMove(workspaceId: WorkspaceId): void;
}

/** Branch icon with the same SSH connection badge the sidebar shows for remote Workspaces. */
function WorkspaceOptionIcon({ workspace }: { workspace: Workspace }) {
  const { t } = useTranslation();
  const { profileId, status } = useWorkspaceSshStatus(workspace);
  return (
    <>
      <BadgedIcon
        className="size-4"
        badge={profileId ? 'remote' : undefined}
        tone={sshBadgeTone(status)}
      >
        <HugeiconsIcon icon={GitBranchIcon} className="size-4" aria-hidden="true" />
      </BadgedIcon>
      {profileId ? (
        <span className="sr-only">{`SSH · ${t(`ssh.status.${status ?? 'disconnected'}`)}`}</span>
      ) : null}
    </>
  );
}

/** Renders the "what should we build in <project>/<workspace>?" hero title, with optional Project/Workspace pickers baked into the same morphing popover surface. */
export function WorkspaceTitle({
  projects,
  project,
  workspace,
  interactive,
  disabled,
  disabledReason,
  onMove,
}: WorkspaceTitleProps) {
  const { t } = useTranslation();
  const [projectOpen, setProjectOpen] = useState(false);
  const [automaticProjectIcons, setAutomaticProjectIcons] = useState<
    Record<string, ProjectIconImage | null>
  >({});
  const [workspaceOpen, setWorkspaceOpen] = useState(false);
  const [pendingProjectId, setPendingProjectId] = useState<string>();
  const openingWorkspaceRef = useRef(false);
  const openFramesRef = useRef<number[]>([]);
  const availableProjects = projects.filter(({ workspaces }) =>
    workspaces.some(({ availability }) => availability === 'available'),
  );
  const pendingProject =
    projects.find(({ project: candidate }) => candidate.id === pendingProjectId) ?? project;
  const availableWorkspaces = pendingProject.workspaces.filter(
    ({ availability }) => availability === 'available',
  );
  const selectedWorkspaceValue = availableWorkspaces.some(({ id }) => id === workspace.id)
    ? workspace.id
    : '';

  useEffect(() => {
    if (!projectOpen) return;
    let active = true;
    const missingIcons = projects.filter(
      ({ project, workspaces }) =>
        project.iconPreference.kind === 'automatic' &&
        project.automaticIcon &&
        !(project.id in automaticProjectIcons) &&
        workspaces.some(({ availability }) => availability === 'available'),
    );
    if (missingIcons.length === 0) return;
    void Promise.all(
      missingIcons.map(
        async ({ project }) =>
          [project.id, await window.hearth.readProjectIcon(project.id).catch(() => null)] as const,
      ),
    ).then((entries) => {
      if (active)
        setAutomaticProjectIcons((current) => ({ ...current, ...Object.fromEntries(entries) }));
    });
    return () => {
      active = false;
    };
  }, [automaticProjectIcons, projectOpen, projects]);

  useEffect(
    () => () => {
      for (const frame of openFramesRef.current) cancelAnimationFrame(frame);
      openFramesRef.current = [];
    },
    [],
  );

  const openWorkspaceAfterProject = (projectId: string) => {
    openingWorkspaceRef.current = true;
    setPendingProjectId(projectId);
    setProjectOpen(false);
    const first = requestAnimationFrame(() => {
      const second = requestAnimationFrame(() => {
        openingWorkspaceRef.current = false;
        setWorkspaceOpen(true);
      });
      openFramesRef.current.push(second);
    });
    openFramesRef.current.push(first);
  };

  const titleTriggerClass =
    'pointer-events-auto min-w-0 border-b border-dotted border-muted-foreground bg-transparent p-0 font-normal tracking-inherit hover:border-foreground focus-visible:border-foreground focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-ring disabled:pointer-events-none';
  const titlePart = (children: ReactNode) => (
    <span className="border-b border-dotted border-muted-foreground">{children}</span>
  );
  const projectPart = interactive ? (
    <MorphPopover
      className="pointer-events-auto inline-flex max-w-[min(18rem,40vw)] align-baseline"
      open={projectOpen}
      onOpenChange={(open) => {
        setProjectOpen(open);
        if (!open && !openingWorkspaceRef.current && !workspaceOpen) setPendingProjectId(undefined);
      }}
    >
      <MorphPopoverTrigger>
        <button
          type="button"
          disabled={disabled}
          className={titleTriggerClass}
          aria-label={t('chat.chooseProject')}
          title={disabledReason}
        >
          <span className="block truncate">{project.project.name}</span>
        </button>
      </MorphPopoverTrigger>
      <MorphPopoverContent
        side="bottom"
        align="start"
        sideOffset={8}
        radius={12}
        className="w-56 max-w-[calc(100vw-2rem)] bg-popover p-1 text-left font-normal tracking-normal text-popover-foreground"
      >
        <MorphPopoverHighlight className="w-full">
          <div role="listbox" aria-label={t('chat.chooseProject')}>
            {availableProjects.map((entry) => {
              const selected = entry.project.id === project.project.id;
              return (
                <MorphPopoverHighlightItem key={entry.project.id} highlighted={selected}>
                  <button
                    type="button"
                    role="option"
                    aria-selected={selected}
                    className="relative z-10 flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-[length:var(--ui-font-size)] outline-none focus-visible:ring-(length:--focus-ring-width) focus-visible:ring-ring/70"
                    onClick={() => openWorkspaceAfterProject(entry.project.id)}
                  >
                    <ProjectIconView
                      preference={entry.project.iconPreference}
                      automatic={automaticProjectIcons[entry.project.id]}
                    />
                    <span className="min-w-0 flex-1 truncate">{entry.project.name}</span>
                    <HugeiconsIcon
                      icon={Tick02Icon}
                      className={cn('size-4 shrink-0', !selected && 'opacity-0')}
                      aria-hidden="true"
                    />
                  </button>
                </MorphPopoverHighlightItem>
              );
            })}
          </div>
        </MorphPopoverHighlight>
      </MorphPopoverContent>
    </MorphPopover>
  ) : (
    titlePart(project.project.name)
  );
  const workspacePart = interactive ? (
    <MorphPopover
      className="pointer-events-auto inline-flex max-w-[min(18rem,40vw)] align-baseline"
      open={workspaceOpen}
      onOpenChange={(open) => {
        setWorkspaceOpen(open);
        if (open) setPendingProjectId((current) => current ?? project.project.id);
        else setPendingProjectId(undefined);
      }}
    >
      <MorphPopoverTrigger>
        <button
          type="button"
          disabled={disabled}
          className={titleTriggerClass}
          aria-label={t('chat.chooseWorkspace')}
          title={disabledReason}
        >
          <span className="block truncate">{workspaceDisplayName(workspace)}</span>
        </button>
      </MorphPopoverTrigger>
      <MorphPopoverContent
        side="bottom"
        align="start"
        sideOffset={8}
        radius={12}
        className="w-56 max-w-[calc(100vw-2rem)] bg-popover p-1 text-left font-normal tracking-normal text-popover-foreground"
      >
        <MorphPopoverHighlight className="w-full">
          <div role="listbox" aria-label={t('chat.chooseWorkspace')}>
            {availableWorkspaces.map((candidate) => {
              const selected = candidate.id === selectedWorkspaceValue;
              return (
                <MorphPopoverHighlightItem key={candidate.id} highlighted={selected}>
                  <button
                    type="button"
                    role="option"
                    aria-selected={selected}
                    className="relative z-10 flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-[length:var(--ui-font-size)] outline-none focus-visible:ring-(length:--focus-ring-width) focus-visible:ring-ring/70"
                    onClick={() => {
                      setWorkspaceOpen(false);
                      setPendingProjectId(undefined);
                      onMove(candidate.id);
                    }}
                  >
                    <WorkspaceOptionIcon workspace={candidate} />
                    <span className="min-w-0 flex-1 truncate">
                      {workspaceDisplayName(candidate)}
                    </span>
                    <HugeiconsIcon
                      icon={Tick02Icon}
                      className={cn('size-4 shrink-0', !selected && 'opacity-0')}
                      aria-hidden="true"
                    />
                  </button>
                </MorphPopoverHighlightItem>
              );
            })}
          </div>
        </MorphPopoverHighlight>
      </MorphPopoverContent>
    </MorphPopover>
  ) : (
    titlePart(workspaceDisplayName(workspace))
  );

  return (
    <div
      role="heading"
      aria-level={1}
      className="flex max-w-3xl flex-wrap items-baseline justify-center gap-x-2 text-center text-3xl font-normal tracking-tight text-foreground"
    >
      <Trans
        i18nKey="chat.emptyTitle"
        components={{ project: projectPart, workspace: workspacePart }}
      />
    </div>
  );
}
