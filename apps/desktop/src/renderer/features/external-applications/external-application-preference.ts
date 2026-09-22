import {
  ExternalApplicationIdSchema,
  type AvailableExternalApplication,
  type ExternalApplicationId,
} from '@hearth/contracts';

export const DEFAULT_EXTERNAL_APPLICATION_STORAGE_KEY = 'hearth-default-open-application';

/** Reads the explicit default application without making browser storage mandatory. */
export function readDefaultExternalApplication(
  storage?: Pick<Storage, 'getItem'>,
): ExternalApplicationId | null {
  try {
    const value =
      storage?.getItem(DEFAULT_EXTERNAL_APPLICATION_STORAGE_KEY) ??
      (typeof window === 'undefined'
        ? null
        : window.localStorage.getItem(DEFAULT_EXTERNAL_APPLICATION_STORAGE_KEY));
    const parsed = ExternalApplicationIdSchema.safeParse(value);
    return parsed.success ? parsed.data : null;
  } catch {
    return null;
  }
}

/** Persists only an allowlisted application identifier. */
export function writeDefaultExternalApplication(
  applicationId: ExternalApplicationId,
  storage?: Pick<Storage, 'setItem'>,
): void {
  const value = ExternalApplicationIdSchema.parse(applicationId);
  try {
    (storage ?? window.localStorage).setItem(DEFAULT_EXTERNAL_APPLICATION_STORAGE_KEY, value);
  } catch {
    // The current Renderer session still reflects the selected application.
  }
}

/** Resolves the effective default while preserving an unavailable explicit preference. */
export function resolveDefaultExternalApplication(
  preferredId: ExternalApplicationId | null,
  available: readonly AvailableExternalApplication[],
): ExternalApplicationId | null {
  if (preferredId && available.some(({ id }) => id === preferredId)) return preferredId;
  return available[0]?.id ?? null;
}
