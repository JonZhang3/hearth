// The Renderer supports a bounded locale set, so one formatter per active language avoids repeated construction.
const sourceControlNumberFormatters = new Map<string, Intl.NumberFormat>();

/** Formats one Source Control integer with locale-aware three-digit grouping. */
export function formatSourceControlNumber(value: number, locale?: string): string {
  const resolvedLocale = locale || 'en';
  let formatter = sourceControlNumberFormatters.get(resolvedLocale);
  if (!formatter) {
    formatter = new Intl.NumberFormat(resolvedLocale, {
      maximumFractionDigits: 0,
      useGrouping: true,
    });
    sourceControlNumberFormatters.set(resolvedLocale, formatter);
  }
  return formatter.format(value);
}
