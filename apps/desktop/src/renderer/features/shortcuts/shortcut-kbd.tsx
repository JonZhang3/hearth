import { Kbd } from '@hearth/ui/components/kbd';
import type { ComponentProps } from 'react';

import { formatShortcut, type ShortcutCommandId } from './shortcut-registry';

/** Renders a registered shortcut with the shared keyboard-label primitive. */
export function ShortcutKbd({
  commandId,
  ...props
}: Omit<ComponentProps<typeof Kbd>, 'children'> & { commandId: ShortcutCommandId }) {
  return <Kbd {...props}>{formatShortcut(commandId, window.hearth.getPlatform())}</Kbd>;
}
