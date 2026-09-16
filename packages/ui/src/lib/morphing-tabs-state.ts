/** Distinguishes a removed active item from an ordinary controlled tab switch. */
export function morphingTabsActiveItemWasRemoved(
  previousActiveId: string | null,
  currentItemIds: readonly string[],
): boolean {
  return previousActiveId !== null && !currentItemIds.includes(previousActiveId);
}
