import type { ContextMenuParams, MenuItemConstructorOptions } from 'electron';

export interface NativeTextContextMenuActions {
  lookUpSelection(): void;
  searchSelection(): void;
}

function selectedTextLabel(selectionText: string): string {
  const normalized = selectionText.trim().replace(/\s+/g, ' ');
  const characters = [...normalized];
  const shortened = characters.length > 24 ? `${characters.slice(0, 24).join('')}…` : normalized;
  return shortened;
}

/** Encodes selected text as an HTTPS Google search without string interpolation. */
export function createGoogleSearchUrl(selectionText: string): string {
  const url = new URL('https://www.google.com/search');
  url.searchParams.set('q', selectionText.trim());
  return url.toString();
}

/** Builds the native editing actions that apply to the clicked text context. */
export function createNativeTextContextMenuTemplate(
  params: Pick<ContextMenuParams, 'editFlags' | 'isEditable' | 'selectionText'>,
  platform: NodeJS.Platform,
  actions: NativeTextContextMenuActions,
): MenuItemConstructorOptions[] {
  const hasSelection = params.selectionText.trim().length > 0;
  if (!params.isEditable && !hasSelection) return [];

  const template: MenuItemConstructorOptions[] = [];
  if (hasSelection) {
    if (platform === 'darwin') {
      template.push({
        label: `Look Up “${selectedTextLabel(params.selectionText)}”`,
        click: actions.lookUpSelection,
      });
    }
    template.push({ label: 'Search with Google', click: actions.searchSelection });
    template.push({ type: 'separator' });
  }

  if (params.isEditable) {
    template.push(
      { role: 'undo', enabled: params.editFlags.canUndo },
      { role: 'redo', enabled: params.editFlags.canRedo },
      { type: 'separator' },
      { role: 'cut', enabled: params.editFlags.canCut },
      { role: 'copy', enabled: params.editFlags.canCopy },
      { role: 'paste', enabled: params.editFlags.canPaste },
      { type: 'separator' },
      { role: 'selectAll', enabled: params.editFlags.canSelectAll },
    );
  } else {
    template.push({ role: 'copy', enabled: params.editFlags.canCopy });
  }

  return template;
}
