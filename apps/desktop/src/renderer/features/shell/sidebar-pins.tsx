import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import {
  SidebarGroup,
  SidebarGroupLabel,
  SidebarGroupContent,
  SidebarMenu,
  SidebarMenuItem,
} from '@hearth/ui/components/sidebar';
import type { ProjectWithWorkspaces, Workspace } from '@hearth/contracts';
import { sidebarTargetKey } from '@hearth/contracts';
import { useSidebarPreferences } from './sidebar-preferences';

/** Pinned Projects and Workspaces own their complete navigation subtree. */
export function SidebarPins({
  projects,
  renderProject,
  renderWorkspace,
}: {
  projects: ProjectWithWorkspaces[];
  renderProject(project: ProjectWithWorkspaces): ReactNode;
  renderWorkspace(workspace: Workspace, project: ProjectWithWorkspaces): ReactNode;
}) {
  const { t } = useTranslation();
  const { state } = useSidebarPreferences();
  if (!state.pins.length) return null;
  return (
    <SidebarGroup>
      <SidebarGroupLabel>{t('navigation.pinned')}</SidebarGroupLabel>
      <SidebarGroupContent>
        <SidebarMenu className="gap-1">
          {state.pins.map(({ target }) => {
            const project = projects.find((entry) =>
              target.kind === 'project'
                ? entry.project.id === target.id
                : entry.workspaces.some((workspace) => workspace.id === target.id),
            );
            if (!project) return null;
            const workspace =
              target.kind === 'workspace'
                ? project.workspaces.find((workspace) => workspace.id === target.id)
                : undefined;
            return (
              <SidebarMenuItem key={sidebarTargetKey(target)}>
                {target.kind === 'project'
                  ? renderProject(project)
                  : workspace
                    ? renderWorkspace(workspace, project)
                    : null}
              </SidebarMenuItem>
            );
          })}
        </SidebarMenu>
      </SidebarGroupContent>
    </SidebarGroup>
  );
}
