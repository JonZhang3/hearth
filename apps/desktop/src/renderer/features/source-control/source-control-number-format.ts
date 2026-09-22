// The Renderer supports a bounded locale set, so one formatter per active language avoids repeated construction.
const sourceControlNumberFormatters = new Map<string, Intl.NumberFormat>();
const sourceControlCompactNumberFormatters = new Map<string, Intl.NumberFormat[]>();
const COMPACT_NUMBER_UNITS = ['', 'K', 'M', 'B', 'T'] as const;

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

/** Formats dense comparison metrics with at most three significant digits. */
export function formatSourceControlCompactNumber(value: number, locale?: string): string {
  const resolvedLocale = locale || 'en';
  const absoluteValue = Math.abs(value);
  if (absoluteValue < 1_000) return formatSourceControlNumber(value, resolvedLocale);

  let unitIndex = Math.min(
    Math.floor(Math.log10(absoluteValue) / 3),
    COMPACT_NUMBER_UNITS.length - 1,
  );
  let scaledValue = value / 1_000 ** unitIndex;
  let fractionDigits = Math.abs(scaledValue) >= 100 ? 0 : Math.abs(scaledValue) >= 10 ? 1 : 2;
  let roundedValue = Number(scaledValue.toFixed(fractionDigits));

  // Promote rounded values such as 999.9K to the next unit instead of rendering 1000K.
  if (Math.abs(roundedValue) >= 1_000 && unitIndex < COMPACT_NUMBER_UNITS.length - 1) {
    unitIndex += 1;
    scaledValue = value / 1_000 ** unitIndex;
    fractionDigits = Math.abs(scaledValue) >= 100 ? 0 : Math.abs(scaledValue) >= 10 ? 1 : 2;
    roundedValue = Number(scaledValue.toFixed(fractionDigits));
  }

  let formatters = sourceControlCompactNumberFormatters.get(resolvedLocale);
  if (!formatters) {
    formatters = [0, 1, 2].map(
      (maximumFractionDigits) =>
        new Intl.NumberFormat(resolvedLocale, {
          maximumFractionDigits,
          useGrouping: false,
        }),
    );
    sourceControlCompactNumberFormatters.set(resolvedLocale, formatters);
  }
  return `${formatters[fractionDigits]?.format(roundedValue) ?? roundedValue}${COMPACT_NUMBER_UNITS[unitIndex]}`;
}
