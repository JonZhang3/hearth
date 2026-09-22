import type { SettingsSection } from '../../store/app-store';

export interface SettingsSearchItem {
  id: string;
  section: SettingsSection;
  sectionLabel: string;
  label: string;
  description?: string;
  keywords?: readonly string[];
}

/** Matches every query token against the localized text attached to a setting. */
export function filterSettingsSearchItems(
  items: readonly SettingsSearchItem[],
  query: string,
): SettingsSearchItem[] {
  const tokens = normalizeSearchText(query).split(' ').filter(Boolean);
  if (tokens.length === 0) return [];

  return items.filter((item) => {
    const searchableText = normalizeSearchText(
      [item.sectionLabel, item.label, item.description, ...(item.keywords ?? [])]
        .filter(Boolean)
        .join(' '),
    );

    return tokens.every((token) => searchableText.includes(token));
  });
}

/** Produces consistent case-insensitive text for Settings search. */
function normalizeSearchText(value: string): string {
  return value.normalize('NFKC').toLocaleLowerCase().replace(/\s+/g, ' ').trim();
}
