import type { TFunction } from 'i18next';
import { userErrorMessage } from '../../user-error-message';

/** Converts workspace failures to localized recovery guidance without exposing IPC diagnostics. */
export function workspaceErrorMessage(message: string, t: TFunction): string {
  return userErrorMessage(message, 'workspaceErrors.generic', t);
}
