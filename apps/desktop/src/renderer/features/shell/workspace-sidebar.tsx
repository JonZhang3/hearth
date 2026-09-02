import { Chat01Icon, Folder01Icon, FolderAddIcon, Settings02Icon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import type { ApplicationSession, ProjectId, ProjectWithWorkspaces, Workspace } from '@hearth/contracts';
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

/** Renders Project and Workspace navigation without exposing runtime details. */
export function WorkspaceSidebar({ isMac, projects, application, onAddProject, onSyncProject, onSelectWorkspace, onShowStandaloneChat, onOpenSettings }: WorkspaceSidebarProps) {
  const { t } = useTranslation();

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
                      {workspaces.map((workspace) => (
                        <SidebarMenuSubItem key={workspace.id}>
                          <SidebarMenuSubButton
                            asChild
                            isActive={application?.currentView === 'workspace' && application.currentWorkspaceId === workspace.id}
                            className={cn('w-full', workspace.availability === 'unavailable' && 'text-muted-foreground')}
                          >
                            <button type="button" onClick={() => onSelectWorkspace(workspace)}>
                              <span className="truncate">
                                {project.vcs === 'none' ? t('navigation.folder') : (workspace.branch ?? t('navigation.detachedHead'))}
                              </span>
                            </button>
                          </SidebarMenuSubButton>
                        </SidebarMenuSubItem>
                      ))}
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
