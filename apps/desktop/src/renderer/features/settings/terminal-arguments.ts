/** Quotes only for editing argv; this text is never evaluated by a shell. */
export function formatTerminalArguments(args: readonly string[]): string {
  return args
    .map((arg) =>
      /[\s'"\\]/.test(arg) ? `"${arg.replace(/\\/g, '\\\\').replace(/"/g, '\\"')}"` : arg,
    )
    .join(' ');
}

/** Supports quoted values while preserving Windows paths and literal shell expressions. */
export function parseTerminalArguments(text: string): string[] | null {
  const args: string[] = [];
  let value = '';
  let quote: string | undefined;
  let started = false;
  for (let index = 0; index < text.length; index++) {
    const character = text[index]!;
    const next = text[index + 1];
    if (character === '\\' && quote === '"' && (next === '"' || next === '\\')) {
      value += next;
      index++;
    } else if (quote) {
      if (character === quote) quote = undefined;
      else value += character;
    } else if (character === '"' || character === "'") {
      quote = character;
      started = true;
    } else if (/\s/.test(character)) {
      if (started) {
        if (!value) return null;
        args.push(value);
        value = '';
        started = false;
      }
    } else {
      value += character;
      started = true;
    }
  }
  if (quote || (started && !value)) return null;
  if (started) args.push(value);
  return args;
}
