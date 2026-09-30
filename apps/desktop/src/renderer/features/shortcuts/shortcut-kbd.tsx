import { useShortcutPreferences } from './shortcut-preferences';
import { Kbd } from '@hearth/ui/components/kbd';
import type { ComponentProps } from 'react';

import { formatShortcut, type ShortcutCommandId } from './shortcut-registry';

/** Renders a registered shortcut with the shared keyboard-label primitive. */
export function ShortcutKbd({
  commandId,
  ...props
}: Omit<ComponentProps<typeof Kbd>, 'children'> & { commandId: ShortcutCommandId }) {
  useShortcutPreferences();
  const label = formatShortcut(commandId, window.hearth.getPlatform());
  if (!label) return null;
  return <Kbd {...props}>{label}</Kbd>;
}
