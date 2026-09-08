import { Chat01Icon, Folder01Icon, FolderAddIcon, Settings02Icon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { TerminalTabSchema, type ApplicationSession, type ProjectId, type ProjectWithWorkspaces, type TerminalAgentActivity, type Workspace, type WorkspaceSession } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarMenuSub,
  SidebarMenuSubButton,
  SidebarMenuSubItem,
} from '@hearth/ui/components/sidebar';
import { cn } from '@hearth/ui/lib/utils';
import { useTranslation } from 'react-i18next';
import type { TFunction } from 'i18next';
import { Fragment } from 'react';
import { useAppStore } from '../../store/app-store';
import { ProviderIcon } from '../providers/provider-icons';
import { providerDisplayName, terminalSessionDisplayTitle } from '../providers/provider-presentation';

interface WorkspaceSidebarProps {
  isMac: boolean;
  projects: ProjectWithWorkspaces[];
  application?: ApplicationSession;
  onAddProject(): void;
  onSyncProject(projectId: ProjectId): void;
  onSelectWorkspace(workspace: Workspace): void;
  onShowStandaloneChat(): void;
  onOpenSettings(): void;
}

/** Resolves a manual Terminal title only from the currently hydrated matching Workspace. */
function terminalCustomTitle(session: WorkspaceSession | undefined, workspaceId: Workspace['id'], tabId: string): string | null | undefined {
  if (session?.workspaceId !== workspaceId) return undefined;
  const tab = session.tabs.find((candidate) => candidate.id === tabId);
  const terminal = tab ? TerminalTabSchema.safeParse(tab) : undefined;
  return terminal?.success ? terminal.data.customTitle : undefined;
}

/** Renders Project and Workspace navigation without exposing runtime details. */
export function WorkspaceSidebar({ isMac, projects, application, onAddProject, onSyncProject, onSelectWorkspace, onShowStandaloneChat, onOpenSettings }: WorkspaceSidebarProps) {
  const { t } = useTranslation();
  const terminalSessions = useAppStore((state) => state.terminalSessions);
  const workspaceSession = useAppStore((state) => state.workspaceSession);
  const unreadAgentSessions = useAppStore((state) => state.unreadAgentSessions);
  const activateTerminalPane = useAppStore((state) => state.activateTerminalPane);

  return (
    <Sidebar className="workspace-sidebar-container select-none" collapsible="offcanvas">
      <SidebarHeader className={cn('window-drag-region h-13 shrink-0 justify-center px-3', isMac && 'pl-21')} />
      <SidebarContent>
        <SidebarGroup>
          <SidebarGroupLabel>{t('navigation.projects')}</SidebarGroupLabel>
          <Button
            className="absolute top-3 right-3"
            variant="ghost"
            size="icon-xs"
            aria-label={t('navigation.addProject')}
            title={t('navigation.addProject')}
            onClick={onAddProject}
          >
            <HugeiconsIcon icon={FolderAddIcon} data-icon="inline-start" aria-hidden="true" />
          </Button>
          <SidebarGroupContent>
            {projects.length === 0 ? (
              <p className="px-2 py-1 text-xs text-muted-foreground">{t('navigation.noProjects')}</p>
            ) : (
              <SidebarMenu>
                {projects.map(({ project, workspaces }) => (
                  <SidebarMenuItem key={project.id}>
                    <div className="flex items-center gap-1">
                      <SidebarMenuButton
                        className="min-w-0 flex-1"
                        onClick={() => workspaces[0] && onSelectWorkspace(workspaces[0])}
                      >
                        <HugeiconsIcon icon={Folder01Icon} aria-hidden="true" />
                        <span>{project.name}</span>
                      </SidebarMenuButton>
                    </div>
                    <SidebarMenuSub>
                      {workspaces.map((workspace) => {
                        const agents = Object.values(terminalSessions).filter((session) => session.workspaceId === workspace.id && session.state === 'running' && session.agent);
                        const hasWaiting = agents.some((session) => session.agent?.activity === 'waiting-input' || session.agent?.activity === 'waiting-permission');
                        const hasWorking = agents.some((session) => session.agent?.activity === 'working');
                        const hasUnread = agents.some((session) => unreadAgentSessions[session.id]);
                        return <Fragment key={workspace.id}>
                        <SidebarMenuSubItem>
                          <SidebarMenuSubButton
                            asChild
                            isActive={application?.currentView === 'workspace' && application.currentWorkspaceId === workspace.id}
                            className={cn('w-full', workspace.availability === 'unavailable' && 'text-muted-foreground')}
                          >
                            <button type="button" onClick={() => onSelectWorkspace(workspace)}>
                              <span className="min-w-0 flex-1 truncate text-left">
                                {project.vcs === 'none' ? t('navigation.folder') : (workspace.branch ?? t('navigation.detachedHead'))}
                              </span>
                              {agents.length > 0 ? <span className="flex shrink-0 items-center gap-1 text-muted-foreground" aria-label={t('navigation.agentCount', { count: agents.length })}>
                                <span className={cn('size-1.5 rounded-full', hasWaiting ? 'bg-amber-500' : hasWorking ? 'bg-primary animate-pulse' : hasUnread ? 'bg-blue-500' : 'bg-muted-foreground/50')} />
                                <span className="tabular-nums">{agents.length}</span>
                              </span> : null}
                            </button>
                          </SidebarMenuSubButton>
                        </SidebarMenuSubItem>
                        {agents.map((session) => session.agent ? (
                          <SidebarMenuSubItem key={session.id} className="ml-4">
                            <SidebarMenuSubButton asChild className="w-full text-muted-foreground">
                              <button type="button" onClick={() => void activateTerminalPane(workspace.id, session.tabId, session.paneId)}>
                                <ProviderIcon kind={session.agent.kind} displayName={providerDisplayName(session.agent.kind)} className="size-3.5" />
                                <span className="min-w-0 flex-1 truncate text-left">{terminalSessionDisplayTitle(
                                  session.agent,
                                  session.terminalTitle,
                                  terminalCustomTitle(workspaceSession, workspace.id, session.tabId),
                                )}</span>
                                <span className="shrink-0 text-[0.9em]">{agentActivityLabel(session.agent.activity, t)}</span>
                                {unreadAgentSessions[session.id] ? <span className="size-1.5 rounded-full bg-blue-500" aria-label={t('navigation.unreadAgent')} /> : null}
                              </button>
                            </SidebarMenuSubButton>
                          </SidebarMenuSubItem>
                        ) : null)}
                        </Fragment>;
                      })}
                    </SidebarMenuSub>
                  </SidebarMenuItem>
                ))}
              </SidebarMenu>
            )}
          </SidebarGroupContent>
        </SidebarGroup>
        <SidebarGroup>
          <SidebarGroupLabel>{t('navigation.chats')}</SidebarGroupLabel>
          <SidebarGroupContent>
            <SidebarMenu>
              <SidebarMenuItem>
                <SidebarMenuButton isActive={application?.currentView === 'standalone-chat'} onClick={onShowStandaloneChat}>
                  <HugeiconsIcon icon={Chat01Icon} aria-hidden="true" />
                  <span>{t('navigation.standaloneChat')}</span>
                </SidebarMenuButton>
              </SidebarMenuItem>
            </SidebarMenu>
          </SidebarGroupContent>
        </SidebarGroup>
      </SidebarContent>
      <SidebarFooter>
        <SidebarMenu>
          <SidebarMenuItem>
            <Button className="w-full justify-start font-normal" variant="ghost" size="default" onClick={onOpenSettings}>
              <HugeiconsIcon icon={Settings02Icon} data-icon="inline-start" aria-hidden="true" />
              <span>{t('navigation.settings')}</span>
            </Button>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarFooter>
    </Sidebar>
  );
}

function agentActivityLabel(activity: TerminalAgentActivity, t: TFunction): string {
  const keys = {
    idle: 'navigation.agentActivity.idle',
    working: 'navigation.agentActivity.working',
    'waiting-permission': 'navigation.agentActivity.waiting-permission',
    'waiting-input': 'navigation.agentActivity.waiting-input',
    done: 'navigation.agentActivity.done',
    unknown: 'navigation.agentActivity.unknown',
  } as const;
  return t(keys[activity]);
}
