import type { ProviderModel } from '@hearth/contracts';

/** Omits missing or redundant descriptions without rewriting Provider-supplied copy. */
export function visibleModelDescription(model: ProviderModel): string | undefined {
  const description = model.description?.trim();
  if (!description) return undefined;
  const lower = description.toLocaleLowerCase();
  if (lower === model.id.toLocaleLowerCase()) return undefined;
  if (lower.includes(model.name.toLocaleLowerCase())) return undefined;
  return description;
}
