import { FolderOpenIcon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { useTranslation } from 'react-i18next';
import type { AvailableExternalApplication } from '@hearth/contracts';
import {
  ContextMenuGroup,
  ContextMenuItem,
  ContextMenuSub,
  ContextMenuSubTrigger,
  ContextMenuPortal,
  ContextMenuSubContent,
} from '@hearth/ui/components/context-menu';
import { ExternalApplicationIcon } from '../external-applications/external-application-icon';
import type { FileExplorerOpenInState } from './file-explorer-open-in';

/** Keeps file links and Explorer menus on the same application ordering and default action. */
export function FileOpenInActions({
  state,
  onOpen,
}: {
  state: FileExplorerOpenInState;
  onOpen: (application: AvailableExternalApplication) => void;
}) {
  const { t } = useTranslation();
  return (
    <ContextMenuGroup>
      <ContextMenuItem onSelect={() => onOpen(state.defaultApplication)}>
        <ExternalApplicationIcon application={state.defaultApplication} />
        {t('fileExplorer.openInApplication', { application: state.defaultApplication.label })}
      </ContextMenuItem>
      <ContextMenuSub>
        <ContextMenuSubTrigger>
          <HugeiconsIcon icon={FolderOpenIcon} strokeWidth={1.75} />
          {t('fileExplorer.openIn')}
        </ContextMenuSubTrigger>
        <ContextMenuPortal>
          <ContextMenuSubContent className="w-56">
            <ContextMenuGroup>
              {state.applications.map((application) => (
                <ContextMenuItem key={application.id} onSelect={() => onOpen(application)}>
                  <ExternalApplicationIcon application={application} />
                  {application.label}
                </ContextMenuItem>
              ))}
            </ContextMenuGroup>
          </ContextMenuSubContent>
        </ContextMenuPortal>
      </ContextMenuSub>
    </ContextMenuGroup>
  );
}
