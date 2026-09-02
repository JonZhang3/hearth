import type { SystemScrollbarVisibility } from '@hearth/contracts';

/** Maps the available platform preference to Hearth's two rendering policies. */
export function resolveSystemScrollbarVisibility(
  platform: NodeJS.Platform,
  macPreference: unknown,
): SystemScrollbarVisibility {
  return platform === 'darwin' && macPreference === 'Always' ? 'always' : 'transient';
}
