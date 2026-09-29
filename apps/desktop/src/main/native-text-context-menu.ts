import { Menu, shell, type BaseWindow, type ContextMenuParams, type WebContents } from 'electron';

import {
  createGoogleSearchUrl,
  createNativeTextContextMenuTemplate,
} from './native-text-context-menu-policy';

/** Installs the shared native editing menu for one trusted WebContents. */
export function installNativeTextContextMenu(
  contents: WebContents,
  ownerWindow?: BaseWindow,
): () => void {
  const handleContextMenu = (_event: Electron.Event, params: ContextMenuParams): void => {
    const template = createNativeTextContextMenuTemplate(params, process.platform, {
      lookUpSelection: () => contents.showDefinitionForSelection(),
      searchSelection: () => {
        void shell.openExternal(createGoogleSearchUrl(params.selectionText)).catch(() => undefined);
      },
    });
    if (template.length === 0) return;

    Menu.buildFromTemplate(template).popup({
      window: ownerWindow,
      frame: params.frame ?? undefined,
      sourceType: params.menuSourceType,
    });
  };

  contents.on('context-menu', handleContextMenu);
  let active = true;
  return () => {
    if (!active) return;
    active = false;
    if (!contents.isDestroyed()) contents.off('context-menu', handleContextMenu);
  };
}
