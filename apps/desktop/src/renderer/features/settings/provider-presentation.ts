import type { ProviderSettingsEntry } from '@hearth/contracts';

export type ProviderStatusTone = 'success' | 'danger' | 'muted';
export type ProviderStatusIconKind = 'check' | 'alert' | 'info' | 'x';
export type ProviderStatusLabelKey =
  | 'settings.providerStatus.authenticated'
  | 'settings.providerStatus.available'
  | 'settings.providerStatus.checking'
  | 'settings.providerStatus.disabled'
  | 'settings.providerStatus.notAuthenticated'
  | 'settings.providerStatus.notFound'
  | 'settings.providerStatus.incompatible'
  | 'settings.providerStatus.unavailable';

export interface ProviderStatusPresentation {
  readonly labelKey: ProviderStatusLabelKey;
  readonly tone: ProviderStatusTone;
  readonly iconKind: ProviderStatusIconKind;
  readonly detail: 'unknown-auth' | 'login' | 'message' | null;
}

/** Derives one accessible status presentation without changing Runtime state. */
export function getProviderStatusPresentation(
  entry: ProviderSettingsEntry,
): ProviderStatusPresentation {
  if (!entry.config.enabled) {
    return {
      labelKey: 'settings.providerStatus.disabled',
      tone: 'muted',
      iconKind: 'info',
      detail: null,
    };
  }
  const snapshot = entry.snapshot;
  if (!snapshot || snapshot.status === 'checking') {
    return {
      labelKey: 'settings.providerStatus.checking',
      tone: 'muted',
      iconKind: 'info',
      detail: null,
    };
  }
  if (!snapshot.installed) {
    return {
      labelKey: 'settings.providerStatus.notFound',
      tone: 'danger',
      iconKind: 'x',
      detail: snapshot.message ? 'message' : null,
    };
  }
  if (snapshot.auth.status === 'unauthenticated' || snapshot.status === 'unauthenticated') {
    return {
      labelKey: 'settings.providerStatus.notAuthenticated',
      tone: 'danger',
      iconKind: 'alert',
      detail: snapshot.auth.loginCommand ? 'login' : snapshot.message ? 'message' : null,
    };
  }
  if (snapshot.status === 'incompatible') {
    return {
      labelKey: 'settings.providerStatus.incompatible',
      tone: 'danger',
      iconKind: 'alert',
      detail: snapshot.message ? 'message' : null,
    };
  }
  if (snapshot.status === 'error' || snapshot.status === 'unavailable') {
    return {
      labelKey: 'settings.providerStatus.unavailable',
      tone: 'danger',
      iconKind: 'x',
      detail: snapshot.message ? 'message' : null,
    };
  }
  if (snapshot.auth.status === 'authenticated') {
    return {
      labelKey: 'settings.providerStatus.authenticated',
      tone: 'success',
      iconKind: 'check',
      detail: null,
    };
  }
  if (snapshot.auth.status === 'not_required') {
    return {
      labelKey: 'settings.providerStatus.available',
      tone: 'success',
      iconKind: 'check',
      detail: snapshot.message ? 'message' : null,
    };
  }
  return {
    labelKey: 'settings.providerStatus.available',
    tone: 'success',
    iconKind: 'check',
    detail: snapshot.message ? 'message' : 'unknown-auth',
  };
}

/** Extracts a compact semantic version from CLI-specific version output. */
export function getProviderVersionLabel(value: string | null | undefined): string | null {
  if (!value) return null;
  const match = /(?:^|\s)v?(\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?)/.exec(value.trim());
  return match?.[1] ? `v${match[1]}` : value.trim();
}

/** Displays both versions only when a newer maintained version is available. */
export function getProviderVersionPresentation(
  entry: ProviderSettingsEntry,
):
  | { readonly kind: 'single'; readonly current: string | null }
  | { readonly kind: 'update'; readonly current: string; readonly latest: string } {
  const current = getProviderVersionLabel(entry.snapshot?.version);
  const latest = getProviderVersionLabel(entry.maintenance.latestVersion);
  return entry.maintenance.updateAvailable && current && latest
    ? { kind: 'update', current, latest }
    : { kind: 'single', current };
}

const REDACTED_TEXT_ALPHABET = 'abcdefghjkmnpqrstuvwxyz23456789';

/** Produces a stable non-secret placeholder while retaining address punctuation. */
export function redactSensitiveText(value: string): string {
  let state = 0x811c9dc5;
  for (let index = 0; index < value.length; index += 1) {
    state ^= value.charCodeAt(index);
    state = Math.imul(state, 0x01000193);
  }
  const nextCharacter = () => {
    state = Math.imul(state ^ (state >>> 13), 0x85ebca6b);
    state = Math.imul(state ^ (state >>> 16), 0xc2b2ae35);
    return REDACTED_TEXT_ALPHABET[Math.abs(state) % REDACTED_TEXT_ALPHABET.length] ?? 'x';
  };
  return Array.from(value, (character) =>
    /[@._-]/.test(character) ? character : nextCharacter(),
  ).join('');
}
