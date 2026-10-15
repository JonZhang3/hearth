/** Compare horizontal whitespace only; retain line endings and original source for display. */
export const whitespaceDiffOptions = {
  ignoreWhitespace: false,
  comparator: (before: string, after: string) =>
    before.replace(/[ \t]/g, '') === after.replace(/[ \t]/g, ''),
};
