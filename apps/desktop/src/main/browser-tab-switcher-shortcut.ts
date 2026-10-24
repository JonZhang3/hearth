/** Only the initiating guest may forward navigation and the held modifier release. */
export function isBrowserTabSwitcherNavigation(
  guestId: number,
  session: { guestId: number; releaseKey?: string } | undefined,
  input: { type: string; key: string },
): boolean {
  if (!session || session.guestId !== guestId) return false;
  return (
    (input.type === 'keyUp' && input.key === session.releaseKey) ||
    (input.type === 'keyDown' &&
      ['Tab', 'Escape', 'Enter', 'ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight'].includes(
        input.key,
      ))
  );
}
